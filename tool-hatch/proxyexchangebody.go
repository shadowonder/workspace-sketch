package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Probe only unknown-length JSON. A small completed body becomes scriptable;
// slow or large bodies are reconstructed from the prefix and the live reader.
// A single reader goroutine owns the upstream body until it reaches EOF/Close.
const exchangeProbeWait = 300 * time.Millisecond

func probeExchangeJSON(ctx context.Context, res *http.Response) {
	if res.ContentLength >= 0 || res.Body == nil || res.Body == http.NoBody ||
		res.StatusCode < 200 || res.StatusCode == http.StatusNoContent || res.StatusCode == http.StatusNotModified || res.StatusCode == http.StatusPartialContent ||
		(res.Request != nil && res.Request.Method == http.MethodHead) ||
		!scriptableContentType(res.Header.Get("Content-Type")) ||
		strings.Contains(strings.ToLower(res.Header.Get("Content-Type")), "ndjson") ||
		(res.Header.Get("Content-Encoding") != "" && !strings.EqualFold(res.Header.Get("Content-Encoding"), "identity")) {
		return
	}
	original := res.Body
	chunks := make(chan probeChunk, 1)
	done := make(chan struct{})
	go func() {
		defer close(chunks)
		buf := make([]byte, 32<<10)
		for {
			n, err := original.Read(buf)
			if n == 0 && err == nil {
				continue
			}
			part := probeChunk{data: append([]byte(nil), buf[:n]...), err: err}
			select {
			case chunks <- part:
			case <-done:
				return
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	prefix := make([]byte, 0)
	timer := time.NewTimer(exchangeProbeWait)
	defer timer.Stop()
	for {
		select {
		case part, ok := <-chunks:
			if !ok {
				res.Body = &probeBody{Reader: bytes.NewReader(prefix), Closer: original, done: done}
				return
			}
			prefix = append(prefix, part.data...)
			if part.err == io.EOF && len(prefix) <= proxyResponseBodyLimit {
				close(done)
				_ = original.Close()
				res.Body = io.NopCloser(bytes.NewReader(prefix))
				res.ContentLength = int64(len(prefix))
				res.TransferEncoding = nil
				res.Header.Set("Content-Length", strconv.Itoa(len(prefix)))
				return
			}
			if part.err != nil || len(prefix) > proxyResponseBodyLimit {
				res.Body = &probeBody{Reader: io.MultiReader(bytes.NewReader(prefix), &probeChannelReader{chunks: chunks}), Closer: original, done: done}
				return
			}
		case <-timer.C:
			res.Body = &probeBody{Reader: io.MultiReader(bytes.NewReader(prefix), &probeChannelReader{chunks: chunks}), Closer: original, done: done}
			return
		case <-ctx.Done():
			close(done)
			_ = original.Close()
			return
		}
	}
}

type probeChunk struct {
	data []byte
	err  error
}
type probeChannelReader struct {
	chunks   <-chan probeChunk
	pending  []byte
	terminal error
}

func (r *probeChannelReader) Read(p []byte) (int, error) {
	for len(r.pending) == 0 && r.terminal == nil {
		part, ok := <-r.chunks
		if !ok {
			r.terminal = io.EOF
			break
		}
		r.pending = part.data
		r.terminal = part.err
	}
	if len(r.pending) > 0 {
		n := copy(p, r.pending)
		r.pending = r.pending[n:]
		return n, nil
	}
	return 0, r.terminal
}

type probeBody struct {
	io.Reader
	io.Closer
	done chan struct{}
	once sync.Once
}

func (b *probeBody) Close() error { b.once.Do(func() { close(b.done) }); return b.Closer.Close() }
