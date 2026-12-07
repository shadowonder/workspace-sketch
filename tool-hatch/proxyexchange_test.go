package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestExchangeRetryTransformsAndDebug(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("X-Next")+" "+string(b))
		n := len(seen)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Add("Set-Cookie", "a=1")
		w.Header().Add("Set-Cookie", "b=2")
		if n == 1 {
			w.WriteHeader(401)
		}
		fmt.Fprint(w, `{"attempt":`+fmt.Sprint(n)+`}`)
	}))
	defer upstream.Close()
	s, address := startProxy(t, ProxyConfig{TargetURL: upstream.URL, SourcePath: "/in", TargetPath: "/mapped", Script: `
 function onRequest(req){context.set('phase','request');req.body=JSON.stringify({transformed:true});}
 function onExchange(req,res){
   if(req.retryCount !== req.attempt-1 || !req.replayAvailable) throw Error('metadata');
   if(req.attempt===1){
     if(context.get('phase')!=='request') throw Error('context');
     context.set('phase','exchange');
     req.allowNonIdempotentReplay=true;
     req.setHeader('X-Next','second');req.path='/next';req.setQuery('q','2');
     if(req.body!=='{"transformed":true}') throw Error('replay');
     req.body=JSON.stringify({next:true});
     res.body='discard'; return true;
   }
   if(req.canRetry) throw Error('POST must authorize each retry');
   req.setHeader('X-Next','ignored');res.status=202;res.body='selected';res.addHeader('Set-Cookie','c=3');return false;
 }
 function onResponse(res){
   if(context.get('phase')!=='exchange') throw Error('context');
   res.body += '-final';res.setHeader('X-Once',String(Number(res.header('X-Once')||0)+1));
 }`})
	s.SetDebug(true)
	got := hookDo(t, "POST", address+"/in/start?q=1", `{"original":true}`)
	if got.status != 202 || got.body != "selected-final" || got.header.Get("X-Once") != "1" || len(got.header.Values("Set-Cookie")) != 3 {
		t.Fatalf("result %+v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0] != `POST /mapped/start?q=1  {"transformed":true}` || seen[1] != `POST /next?q=2 second {"next":true}` {
		t.Fatalf("attempts %q", seen)
	}
	status := s.Status()
	if len(status.Activity) != 1 || status.Activity[0].Status != 202 {
		t.Fatalf("activity %+v", status)
	}
	capture := s.Capture(status.Activity[0].ID)
	// Inspect the public preview contract as well as retained internal accounting.
	if !strings.Contains(fmt.Sprint(capture), "selected-final") || !strings.Contains(fmt.Sprint(capture), `{"next":true}`) || strings.Contains(fmt.Sprint(capture), "discard") {
		t.Fatalf("capture %+v", capture)
	}
}

func TestExchangeDecisionsAndSafety(t *testing.T) {
	for _, c := range []struct {
		name, method, body, script string
		attempts, status           int
	}{
		{"absent", "GET", "", `function onResponse(r){}`, 1, 401},
		{"false", "GET", "", `function onExchange(q,r){q.path='/ignored';return false}`, 1, 401},
		{"true-limit", "GET", "", `function onExchange(q,r){return q.attempt<4}`, 4, 401},
		{"method-change-denied", "GET", "", `function onExchange(q,r){q.method="POST";return true}`, 1, 401},
		{"post-denied", "POST", "json", `function onExchange(q,r){return true}`, 1, 401},
		{"post-authorized", "POST", "json", `function onExchange(q,r){q.allowNonIdempotentReplay=true;return q.attempt<4}`, 4, 401},
		{"oversized", "PUT", strings.Repeat("x", proxyReplayDefaultMiB*proxyReplayMiB+1), `function onExchange(q,r){if(q.replayAvailable)throw Error('available');return true}`, 1, 401},
		{"invalid", "GET", "", `function onExchange(q,r){return 1}`, 1, 500},
		{"undefined", "GET", "", `function onExchange(q,r){}`, 1, 500},
		{"promise", "GET", "", `async function onExchange(q,r){return true}`, 1, 500},
		{"throw", "GET", "", `function onExchange(q,r){throw Error('fixture')}`, 1, 500},
		{"unavailable-body", "POST", strings.Repeat("x", proxyReplayDefaultMiB*proxyReplayMiB+1), `function onExchange(q,r){q.body='bad';return true}`, 1, 500},
		{"denied-response-edits", "POST", "json", `function onExchange(q,r){r.status=201;r.body='changed';r.setHeader('X-Changed','yes');return true}`, 1, 401},
	} {
		t.Run(c.name, func(t *testing.T) {
			var n atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				n.Add(1)
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(401)
				fmt.Fprint(w, "original")
			}))
			defer upstream.Close()
			_, addr := startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: c.script})
			got := hookDo(t, c.method, addr+"/", c.body)
			if int(n.Load()) != c.attempts || got.status != c.status {
				t.Fatalf("attempts %d result %+v", n.Load(), got)
			}
			if c.name == "denied-response-edits" && (got.body != "original" || got.header.Get("X-Changed") != "") {
				t.Fatalf("edits leaked %+v", got)
			}
		})
	}
	if _, err := compileProxyScript(`var onExchange=3`, nil); err == nil {
		t.Fatal("accepted non-function")
	}
}

func TestExchangeStreamingAndUnknownUpload(t *testing.T) {
	var n atomic.Int32
	release := make(chan struct{})
	defer close(release)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if r.URL.Path == "/upload" {
			io.Copy(io.Discard, r.Body)
			fmt.Fprint(w, "upload")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer upstream.Close()
	_, addr := startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: `function onExchange(q,r){if(q.path==='/upload'){if(q.replayAvailable)throw Error('stream upload');return true;}if(r.bodyAvailable)throw Error('stream response');return false;}`})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", addr+"/sse", nil)
	start := time.Now()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 13)
	_, err = io.ReadFull(res.Body, data)
	res.Body.Close()
	if err != nil || string(data) != "data: first\n\n" || time.Since(start) > time.Second {
		t.Fatalf("stream %q %v", data, err)
	}
	req, _ = http.NewRequest("POST", addr+"/upload", io.NopCloser(strings.NewReader("unknown")))
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || n.Load() != 2 {
		t.Fatalf("stream replay %d %d", res.StatusCode, n.Load())
	}
}

func TestExchangeConcurrent(t *testing.T) {
	var n atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { n.Add(1); fmt.Fprint(w, "ok") }))
	defer upstream.Close()
	s, addr := startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: `function onExchange(q,r){return q.attempt===1 && q.canRetry;}`})
	s.SetDebug(true)
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got := hookDo(t, "GET", addr+"/", "")
			if got.status != 200 {
				t.Errorf("status %d", got.status)
			}
		}()
	}
	wg.Wait()
	if n.Load() < 40 || n.Load() > 80 || len(s.Status().Activity) != 40 {
		t.Fatalf("counts %d %+v", n.Load(), s.Status())
	}
}

func TestExchangeTimeoutCancelAndTransportFailure(t *testing.T) {
	old := proxyScriptTimeout
	proxyScriptTimeout = 60 * time.Millisecond
	defer func() { proxyScriptTimeout = old }()
	upstream := jsonUpstream(t)
	for _, script := range []string{`function onExchange(q,r){while(true){}}`, `function onExchange(q,r){http.request({url:'` + upstream.URL + `'});throw Error('fixture')}`} {
		_, addr := startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: script})
		got := hookDo(t, "GET", addr+"/", "")
		if got.status != 500 || got.header.Get("X-ToolHatch-Proxy-Error") != "script" {
			t.Fatalf("failure %+v", got)
		}
	}
	entered := make(chan struct{})
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(entered); <-r.Context().Done() }))
	defer helper.Close()
	s, addr := startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: `function onExchange(q,r){http.request({url:'` + helper.URL + `'});return true;}`})
	done := make(chan struct{})
	go func() { defer close(done); hookDo(t, "GET", addr+"/", "") }()
	<-entered
	s.Stop()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Stop did not cancel hook")
	}
	// A transport failure must not invoke onExchange or turn it into a script error.
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	target := dead.URL
	dead.Close()
	_, addr = startProxy(t, ProxyConfig{TargetURL: target, Script: `function onExchange(q,r){throw Error('must not run')}`})
	got := hookDo(t, "GET", addr+"/", "")
	if got.status != 502 || got.header.Get("X-ToolHatch-Proxy-Error") != "upstream" {
		t.Fatalf("transport %+v", got)
	}
}

type exchangeRoundTripFunc func(*http.Request) (*http.Response, error)

func (f exchangeRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type exchangeCloseBody struct {
	io.Reader
	closed bool
}

func (b *exchangeCloseBody) Close() error { b.closed = true; return nil }

func TestExchangeOwnershipCloseAndAdmission(t *testing.T) {
	script, err := compileProxyScript(`function onExchange(q,r){q.setHeader('X-Next','changed');return q.attempt===1}`, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := &proxyHandler{script: script}
	slots := make(chan struct{}, 1)
	var bodies []*exchangeCloseBody
	var requests []*http.Request
	transport := &exchangeTransport{h: h, slots: slots, base: exchangeRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.GetBody != nil {
			t.Fatal("replay factory exposed to base transport")
		}
		requests = append(requests, r)
		body := &exchangeCloseBody{Reader: strings.NewReader("ok")}
		bodies = append(bodies, body)
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: body, ContentLength: 2}, nil
	})}
	req, _ := http.NewRequest("GET", "http://configured.test/a", nil)
	res, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 || !bodies[0].closed || bodies[1].closed || requests[0].Header.Get("X-Next") != "" || requests[1].Header.Get("X-Next") != "changed" {
		t.Fatal("ownership/close contract")
	}
	if len(slots) != 1 {
		t.Fatal("admission released before selected response close")
	}
	res.Body.Close()
	res.Body.Close() // idempotent admission release
	if len(slots) != 0 {
		t.Fatal("slot leaked")
	}
	// Saturation forwards immediately with no replay, without reading the upload.
	slots <- struct{}{}
	bodies = nil
	requests = nil
	req, _ = http.NewRequest("PUT", "http://configured.test/a", strings.NewReader("body"))
	res, err = transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if len(requests) != 1 {
		t.Fatal("retried without replay admission")
	}
	<-slots
}

func TestExchangeClientCancelAndBodyReadTimeout(t *testing.T) {
	old := proxyScriptTimeout
	proxyScriptTimeout = 100 * time.Millisecond
	defer func() { proxyScriptTimeout = old }()
	entered := make(chan struct{}, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		entered <- struct{}{}
		<-r.Context().Done()
	}))
	defer upstream.Close()
	s, addr := startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: `function onExchange(q,r){r.body;return false;}`})
	got := hookDo(t, "GET", addr+"/", "")
	if got.status != 500 || got.header.Get("X-ToolHatch-Proxy-Error") != "script" {
		t.Fatalf("read timeout %+v", got)
	}
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", addr+"/", nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		res, _ := http.DefaultClient.Do(req)
		if res != nil {
			res.Body.Close()
		}
	}()
	<-entered
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("client cancellation stuck")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		status := s.Status()
		if status.Requests == 2 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("canceled exchange remained pending")
}

func TestExchangeStopDuringSnapshot(t *testing.T) {
	upstream := jsonUpstream(t)
	s, addr := startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: `function onExchange(q,r){return true}`})
	conn, err := net.Dial("tcp", strings.TrimPrefix(addr, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprint(conn, "PUT / HTTP/1.1\r\nHost: localhost\r\nContent-Length: 100\r\n\r\nx")
	deadline := time.Now().Add(time.Second)
	for len(s.Status().Activity) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(s.Status().Activity) == 0 {
		t.Fatal("request not admitted")
	}
	started := time.Now()
	s.Stop()
	if time.Since(started) > time.Second {
		t.Fatal("Stop waited for a slow snapshot")
	}
}

func TestExchangeUnknownLengthGatewayRetry(t *testing.T) {
	var attempts atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		n := attempts.Add(1)
		if string(body) != "payload" || (n > 1 && r.Header.Get("X-Retry") != fmt.Sprint(n)) {
			t.Errorf("attempt %d body %q header %q", n, body, r.Header.Get("X-Retry"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Original", "kept")
		if n < 5 {
			w.WriteHeader(400)
			w.(http.Flusher).Flush()
			fmt.Fprint(w, `{"error":{"code":"invalid_encrypted_content"}}`)
			return
		}
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer upstream.Close()
	s, addr := startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: `
 function onExchange(req,resp){
  if (!resp.bodyAvailable) throw Error('small JSON unavailable');
  if (resp.status===400 && JSON.parse(resp.body).error.code==='invalid_encrypted_content') {
   req.allowNonIdempotentReplay=true;
   req.setHeader('X-Retry',String(req.attempt+1));
   return true;
  }
  resp.setHeader('X-Final','selected'); return false;
 }`})
	got := hookDo(t, "POST", addr+"/", "payload")
	if attempts.Load() != 5 || got.status != 200 || got.body != `{"ok":true}` || got.header.Get("X-Final") != "selected" {
		t.Fatalf("attempts=%d result=%+v", attempts.Load(), got)
	}
	if len(s.Status().Activity) != 1 || s.Status().Activity[0].Status != 200 {
		t.Fatal("activity")
	}
}

func TestExchangeUnlimitedStopsOnCancel(t *testing.T) {
	var attempts atomic.Int32
	entered := make(chan struct{}, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		select {
		case entered <- struct{}{}:
		default:
		}
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"retry":true}`)
	}))
	defer upstream.Close()
	s, addr := startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: `function onExchange(q,r){return true}`})
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", addr+"/", nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		res, _ := http.DefaultClient.Do(req)
		if res != nil {
			res.Body.Close()
		}
	}()
	<-entered
	deadline := time.Now().Add(2 * time.Second)
	for attempts.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if attempts.Load() < 3 {
		cancel()
		t.Fatal("retry stopped prematurely")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancel stuck")
	}
	s.Stop()
}

func TestExchangeUnknownLengthOversizeAndSlowForward(t *testing.T) {
	for _, slow := range []bool{false, true} {
		t.Run(fmt.Sprint(slow), func(t *testing.T) {
			body := strings.Repeat("x", proxyResponseBodyLimit+100)
			release := make(chan struct{})
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.(http.Flusher).Flush()
				if slow {
					fmt.Fprint(w, "first")
					w.(http.Flusher).Flush()
					<-release
					fmt.Fprint(w, "rest")
				} else {
					fmt.Fprint(w, body)
				}
			}))
			defer upstream.Close()
			_, addr := startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: `function onExchange(q,r){if(r.bodyAvailable)throw Error('unexpected body');return false}`})
			req, _ := http.NewRequest("GET", addr+"/", nil)
			started := time.Now()
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if slow {
				if time.Since(started) > time.Second {
					t.Fatal("stream headers delayed")
				}
				close(release)
			}
			got, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatal(err)
			}
			want := body
			if slow {
				want = "firstrest"
			}
			if string(got) != want {
				t.Fatalf("body size %d", len(got))
			}
		})
	}
}

func TestReplayLimitEnvironment(t *testing.T) {
	t.Setenv("TOOLHATCH_PROXY_REPLAY_LIMIT_MIB", "10")
	if got := proxyReplayLimitFromEnv(); got != 10*proxyReplayMiB {
		t.Fatal(got)
	}
	os.Unsetenv("TOOLHATCH_PROXY_REPLAY_LIMIT_MIB")
	if got := proxyReplayLimitFromEnv(); got != 10*proxyReplayMiB {
		t.Fatal(got)
	}
	for _, c := range []struct {
		value string
		want  int
	}{
		{"20", 20}, {"50", 50}, {"1", 1}, {"0", 10}, {"-1", 10}, {"65", 10}, {"bad", 10}, {"1.5", 10}, {"", 10}, {"999999999999999999999999", 10},
	} {
		t.Setenv("TOOLHATCH_PROXY_REPLAY_LIMIT_MIB", c.value)
		if got := proxyReplayLimitFromEnv(); got != c.want*proxyReplayMiB {
			t.Fatalf("%q => %d", c.value, got)
		}
	}
}

func TestReplayConfiguredAboveOldLimit(t *testing.T) {
	t.Setenv("TOOLHATCH_PROXY_REPLAY_LIMIT_MIB", "2")
	payload := strings.Repeat("x", (1<<20)+100)
	var count atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		n := count.Add(1)
		if len(b) != len(payload)+1 || b[len(b)-1] != '!' {
			t.Errorf("attempt %d body length %d", n, len(b))
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "ok")
	}))
	defer upstream.Close()
	_, addr := startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: `function onRequest(q){q.body=q.body+'!'} function onExchange(q,r){if(q.attempt===1){if(!q.replayAvailable)throw Error('not replayable');return true}return false}`})
	got := hookDo(t, "PUT", addr+"/", payload)
	if got.status != 200 || count.Load() != 2 {
		t.Fatalf("status %d attempts %d", got.status, count.Load())
	}
}

func TestReplayConfiguredLimitDeniesOversizeAndEdits(t *testing.T) {
	t.Setenv("TOOLHATCH_PROXY_REPLAY_LIMIT_MIB", "2")
	payload := strings.Repeat("x", 2*proxyReplayMiB+1)
	var count atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		count.Add(1)
		fmt.Fprint(w, "ok")
	}))
	defer upstream.Close()
	_, addr := startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: `function onExchange(q,r){if(q.replayAvailable)throw Error('oversize replay');return true}`})
	got := hookDo(t, "PUT", addr+"/", payload)
	if got.status != 200 || count.Load() != 1 {
		t.Fatalf("status %d attempts %d", got.status, count.Load())
	}
	// A body that becomes too large only in onExchange uses the same 2 MiB cap.
	_, addr = startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: `function onExchange(q,r){q.body='x'.repeat(2097153);return true}`})
	got = hookDo(t, "PUT", addr+"/", "small")
	if got.status != 500 || !strings.Contains(got.body, "2 MiB") {
		t.Fatalf("edit result %+v", got)
	}
}

func TestReplayConfiguredSnapshotAboveOldLimit(t *testing.T) {
	t.Setenv("TOOLHATCH_PROXY_REPLAY_LIMIT_MIB", "2")
	payload := strings.Repeat("z", (1<<20)+17)
	var count atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if string(b) != payload {
			t.Errorf("snapshot changed on attempt %d", count.Load()+1)
		}
		count.Add(1)
		fmt.Fprint(w, "ok")
	}))
	defer upstream.Close()
	_, addr := startProxy(t, ProxyConfig{TargetURL: upstream.URL, Script: `function onExchange(q,r){return q.attempt===1}`})
	got := hookDo(t, "PUT", addr+"/", payload)
	if got.status != 200 || count.Load() != 2 {
		t.Fatalf("status %d attempts %d", got.status, count.Load())
	}
}
