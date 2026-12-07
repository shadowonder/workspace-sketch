package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/dop251/goja"
)

const proxyReplayDefaultMiB = 10
const proxyReplayMaxMiB = 64
const proxyReplayMiB = 1 << 20

// Invalid or excessive values fall back to the documented default. Keep the
// cap finite because each admitted exchange may hold a full body in memory.
func proxyReplayLimitFromEnv() int {
	value, ok := os.LookupEnv("TOOLHATCH_PROXY_REPLAY_LIMIT_MIB")
	if !ok {
		return proxyReplayDefaultMiB * proxyReplayMiB
	}
	mib, err := strconv.Atoi(value)
	if err != nil || mib < 1 || mib > proxyReplayMaxMiB {
		return proxyReplayDefaultMiB * proxyReplayMiB
	}
	return mib * proxyReplayMiB
}

func (h *proxyHandler) replayBodyLimit() int {
	if h.replayLimit > 0 {
		return h.replayLimit
	}
	return proxyReplayDefaultMiB * proxyReplayMiB
}

const proxyReplaySlots = 16

// One wrapper per running handler. Slots bound replay storage across concurrent
// exchanges; admission never waits or changes forwarding for ineligible bodies.
type exchangeTransport struct {
	base  http.RoundTripper
	h     *proxyHandler
	slots chan struct{}
}

func (t *exchangeTransport) RoundTrip(out *http.Request) (*http.Response, error) {
	h := t.h
	limit := h.replayBodyLimit()
	// Keep replay buffers off ReverseProxy's retained outbound request.
	out = out.Clone(out.Context())
	replay := false
	var release func()
	defer func() {
		if release != nil {
			release()
		}
	}()
	if out.Body == nil || out.Body == http.NoBody || (out.ContentLength >= 0 && out.ContentLength <= int64(limit)) {
		select {
		case t.slots <- struct{}{}:
			release = func() { <-t.slots }
			if out.Body == nil || out.Body == http.NoBody || out.GetBody != nil {
				replay = true
			} else {
				original := out.Body
				data, err := io.ReadAll(io.LimitReader(original, int64(limit)+1))
				if err != nil {
					_ = original.Close()
					return nil, err
				}
				// A malformed length must not lose bytes or turn into a replayable body.
				if int64(len(data)) == out.ContentLength {
					_ = original.Close()
					out.Body = io.NopCloser(bytes.NewReader(data))
					out.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }
					replay = true
				} else {
					out.Body = &replayPrefixBody{Reader: io.MultiReader(bytes.NewReader(data), original), Closer: original}
				}
			}
		default:
		}
	}
	current := out
	for attempt := 1; ; attempt++ {
		// Snapshot before handing current to the transport, which owns its Body and
		// may still be closing it after RoundTrip returns. Never edit that request.
		next := current.Clone(current.Context())
		next.Body, next.GetBody = http.NoBody, nil
		if replay && current.GetBody != nil {
			body, err := current.GetBody()
			if err != nil {
				_ = current.Body.Close()
				return nil, err
			}
			next.Body, next.GetBody = body, current.GetBody
		}
		if !replay {
			h.captureExchangeRequest(current)
		}
		// Keep our replay factory private: adding GetBody must not enable
		// new transport-level retries for a POST carrying an idempotency header.
		wire := current.Clone(current.Context())
		wire.GetBody = nil
		res, err := t.base.RoundTrip(wire)
		if err != nil {
			if replay {
				h.captureExchangeRequest(current.Clone(current.Context()))
			}
			_ = next.Body.Close()
			if res != nil && res.Body != nil {
				_ = res.Body.Close()
			}
			return nil, err
		}
		res.Request = current
		probeExchangeJSON(current.Context(), res)
		retry, err := h.runExchangeHook(next, res, attempt, replay)
		if err != nil {
			if replay {
				h.captureExchangeRequest(current.Clone(current.Context()))
			}
			_ = next.Body.Close()
			_ = res.Body.Close()
			return nil, err
		}
		permitted := replay && replaySafe(current.Method, next) && next.ContentLength <= int64(limit)
		if !retry || !permitted {
			_ = next.Body.Close()
			if replay {
				h.captureExchangeRequest(current.Clone(current.Context()))
			}
			// Response hooks need only request metadata. Keep admission until
			// the selected body closes as the base transport may still retain
			// its request while a response is streaming.
			selected := current.Clone(current.Context())
			selected.Body, selected.GetBody = http.NoBody, nil
			res.Request = selected
			if release != nil {
				res.Body = &exchangeSelectedBody{ReadCloser: res.Body, release: release}
				release = nil
			}
			return res, nil
		}
		_ = res.Body.Close() // never drain a streaming intermediate response
		stripExchangeHopHeaders(next.Header)
		current = next
	}
}

// Admission follows the selected response lifecycle, including long streams.
// Closing through a response hook and later through ReverseProxy releases once.
type exchangeSelectedBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (b *exchangeSelectedBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.release)
	return err
}

type replayPrefixBody struct {
	io.Reader
	io.Closer
}

// The script must explicitly attest application/server replay safety for any
// non-idempotent method, for BOTH the sent and proposed method. A key/header
// alone is deliberately insufficient: the engine cannot know server semantics.
func replaySafe(sent string, next *http.Request) bool {
	authorized, _ := next.Context().Value(safeReplayKey{}).(bool)
	return (idempotentMethod(sent) && idempotentMethod(next.Method)) || authorized
}
func idempotentMethod(method string) bool {
	switch method {
	case "GET", "HEAD", "PUT", "DELETE", "OPTIONS", "TRACE":
		return true
	}
	return false
}

type safeReplayKey struct{}

func (h *proxyHandler) captureExchangeRequest(req *http.Request) {
	if ex := exchangeOf(req.Context()); ex != nil && ex.capture != nil {
		h.svc.captureRequest(ex.capture, req)
	}
}

func (h *proxyHandler) runExchangeHook(next *http.Request, res *http.Response, attempt int, replay bool) (bool, error) {
	ctx, cancel := context.WithTimeout(next.Context(), proxyScriptTimeout)
	defer cancel()
	p, stop, err := newProxyRuntime(ctx, h.script.program, h.client, h.shared, h.log)
	defer stop()
	fail := func(err error) (bool, error) {
		return false, &scriptFailure{http.StatusInternalServerError, err.Error()}
	}
	if err != nil {
		return fail(err)
	}
	state, req, path := p.requestObject(next)
	state.limit = h.replayBodyLimit()
	_ = req.Set("attempt", attempt)
	_ = req.Set("retryCount", attempt-1)
	_ = req.Set("replayAvailable", replay)
	_ = req.Set("canRetry", replay && idempotentMethod(next.Method))
	_ = req.Set("allowNonIdempotentReplay", false)
	state.unavailable = !replay

	originalHeader := res.Header.Clone()
	response, obj := p.responseObject(res)
	upstreamBody := res.Body
	stopRead := context.AfterFunc(ctx, func() { _ = upstreamBody.Close() })
	defer stopRead()
	hook, err := p.hook("onExchange")
	if err != nil {
		return fail(err)
	}
	if hook == nil {
		return fail(errors.New("Script error: onExchange is no longer defined."))
	}
	p.active = true
	result, err := hook(goja.Undefined(), req, obj)
	p.active = false
	if err != nil {
		return fail(scriptError(ctx, err))
	}
	if ctx.Err() != nil {
		return fail(scriptError(ctx, ctx.Err()))
	}
	// V1 deliberately requires a boolean; promises and truthy values are errors.
	retry, ok := result.Export().(bool)
	if !ok {
		return fail(errors.New("Script error: onExchange must return true or false."))
	}
	if state.tooLarge {
		return false, &scriptFailure{http.StatusRequestEntityTooLarge, fmt.Sprintf("Request body exceeds the %d MiB replay limit.", h.replayBodyLimit()/proxyReplayMiB)}
	}
	if !retry {
		return false, response.apply(obj.Get("status"))
	}
	// Ignore response edits on true, including when replay is denied. Restore
	// original bytes if the hook read or replaced the response body.
	res.Header = originalHeader
	if response.bodyRead {
		response.body, response.bodySet = response.originalBody, false
	}
	if err := response.apply(p.rt.ToValue(res.StatusCode)); err != nil {
		return false, err
	}
	if err := state.apply(req.Get("method").String(), req.Get("path").String(), path); err != nil {
		return false, err
	}
	if v, ok := req.Get("allowNonIdempotentReplay").Export().(bool); ok && v {
		*next = *next.WithContext(context.WithValue(next.Context(), safeReplayKey{}, true))
	}
	return true, nil
}

func stripExchangeHopHeaders(header http.Header) {
	for _, v := range header.Values("Connection") {
		for _, name := range strings.Split(v, ",") {
			header.Del(strings.TrimSpace(name))
		}
	}
	for _, name := range []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade", "Content-Length"} {
		header.Del(name)
	}
}
