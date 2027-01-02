package ai

import (
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

func TestNormalizeBaseURL(t *testing.T) {
	for _, tc := range []struct {
		input, want string
		local       bool
	}{
		{" HTTP://LOCALHOST:80/ ", "http://localhost", true},
		{"http://127.28.0.3:08080/v1/", "http://127.28.0.3:8080/v1", true},
		{"http://[0:0:0:0:0:0:0:1]:11434/v1", "http://[::1]:11434/v1", true},
		{"https://LOCALHOST/path/chat/completions/", "https://localhost/path", true},
		{"https://API.Example.COM:443/Org/v1/", "https://api.example.com/Org/v1", false},
		{"https://localhost.example.org:8443", "https://localhost.example.org:8443", false},
		{"https://[2001:db8::1]:8443/test", "https://[2001:db8::1]:8443/test", false},
	} {
		got, local, err := NormalizeBaseURL(tc.input)
		if err != nil || got != tc.want || local != tc.local {
			t.Errorf("normalize %q: got %q, local=%t, err=%v", tc.input, got, local, err)
		}
		again, localAgain, err := NormalizeBaseURL(got)
		if err != nil || again != got || localAgain != local {
			t.Errorf("unstable endpoint %q", got)
		}
	}
	for _, raw := range []string{
		"", "localhost:8080", "file:///tmp", "https:///v1", "http://localhost.example.com", "http://192.0.2.10",
		"http://[localhost]", "http://[::1%25lo0]", "http://127.0.0.1:0", "https://example.org:65536", "https://example.org:",
		"https://user:password@example.org/", "https://example.org?", "https://example.org/?k=secret", "https://example.org#",
		"http://localhost/a/%2e%2e/b", "http://localhost/a%2fb", "http://localhost/v1%0d", "https://example.org/v1#x",
	} {
		if canonical, local, err := NormalizeBaseURL(raw); err == nil || local || canonical != "" {
			t.Error("accepted invalid address")
		}
	}
}

func TestListModels(t *testing.T) {
	for _, tc := range []struct{ base, path, key, auth string }{
		{"", "/models", "", ""},
		{"/v1/", "/v1/models", "test-key", "Bearer test-key"},
		{"/custom/v1/chat/completions", "/custom/v1/models", "", ""},
	} {
		t.Run(tc.path, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.RequestURI != tc.path || r.ContentLength != 0 ||
					r.Header.Get("Accept") != "application/json" || r.Header.Get("Authorization") != tc.auth {
					t.Error("unexpected model list request")
				}
				io.WriteString(w, `{"data":[{"id":"z:latest","owned_by":"ignored"},{"id":" org/a "},
					{"id":"z:latest"},{"id":""},{"name":"ignored"},{"id":"bad\nline"},{"id":"bad\u202e"}]}`)
			}))
			defer server.Close()
			got, err := ListModels(t.Context(), server.URL+tc.base, []byte(tc.key))
			if err != nil || !slices.Equal(got, []string{"org/a", "z:latest"}) {
				t.Fatalf("unexpected models: %q, err=%v", got, err)
			}
		})
	}
}

func TestListModelsRejectsInvalidResponses(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want error
	}{
		"empty":     {`{"data":[]}`, errNoModels},
		"unusable":  {`{"data":[{"id":" "},{"id":"\u0000"}]}`, errNoModels},
		"missing":   {`{"models":[{"id":"other"}]}`, errModelList},
		"error":     {`{"error":{"message":"private"},"data":[{"id":"partial"}]}`, errModelList},
		"trailing":  {`{"data":[{"id":"partial"}]}{}`, errModelList},
		"oversized": {`{"data":[{"id":"partial"}]}` + strings.Repeat(" ", maxResponseBytes), errResponseLimit},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			if models, err := ListModels(t.Context(), server.URL, nil); !errors.Is(err, tc.want) || len(models) != 0 {
				t.Errorf("invalid list returned %d models, err=%v", len(models), err)
			}
		})
	}
}

func TestListModelsHTTPFailures(t *testing.T) {
	const confidential = "private-model-key"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/307/models":
			http.Redirect(w, r, "/redirected", http.StatusTemporaryRedirect)
		case "/401/models":
			http.Error(w, confidential, http.StatusUnauthorized)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	for _, code := range []string{"307", "401", "404"} {
		models, err := ListModels(t.Context(), server.URL+"/"+code, []byte(confidential))
		if err == nil || len(models) != 0 || strings.Contains(err.Error(), confidential) {
			t.Fatal("missing or unsafe list failure")
		}
		for _, english := range []bool{false, true} {
			msg := ErrorText(err, english)
			if !strings.Contains(msg, code) || strings.Contains(msg, confidential) || (code == "404" && !strings.Contains(msg, "/v1")) {
				t.Errorf("unexpected model list feedback for HTTP %s", code)
			}
		}
	}
	if requests.Load() != 3 {
		t.Error("model list request retried or followed a redirect")
	}
}

const probeResponse = `{"choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`

func TestConnectionProbeBinding(t *testing.T) {
	var first, second atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("new address reused previous credential")
		}
		io.WriteString(w, probeResponse)
	}))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.Add(1)
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("invalid probe headers")
		}
		if !strings.HasPrefix(r.Host, "localhost:") || r.URL.Path != "/v1/chat/completions" {
			t.Error("incorrect endpoint or path")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != `{"model":"example","messages":[{"role":"user","content":"Reply with OK."}],"stream":false}` {
			t.Error("unexpected connection probe payload")
		}
		if first.Load() == 1 {
			io.WriteString(w, probeResponse)
			return
		}
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	base := strings.Replace(server.URL, "127.0.0.1", "localhost", 1) + "/v1/"
	key := []byte("test-key")
	if err := TestConnection(t.Context(), base, "example", key); err != nil {
		t.Fatal(err)
	}
	if err := TestConnection(t.Context(), base+"chat/completions", "example", key); err == nil || second.Load() != 0 {
		t.Fatal("followed service redirect")
	}
	if err := TestConnection(t.Context(), other.URL, "example", nil); err != nil {
		t.Fatal(err)
	}
	if err := TestConnection(t.Context(), base, "example", []byte("bad\r\nheader")); err == nil {
		t.Fatal("invalid credential transmitted")
	}
	if first.Load() != 2 || second.Load() != 1 {
		t.Fatal("unexpected HTTP request count")
	}
	local := newTransport(true)
	if local.Proxy != nil {
		t.Fatal("loopback request may use a proxy")
	}
	if _, err := local.DialContext(t.Context(), "tcp", "192.0.2.1:8080"); !errors.Is(err, errAddress) {
		t.Fatal("loopback dialer did not enforce its destination")
	}
}

func TestModelTransportTLS(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		io.WriteString(w, probeResponse)
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	if err := TestConnection(t.Context(), server.URL, "example", []byte("test-key")); !errors.Is(err, errConnect) || requests.Load() != 0 {
		t.Fatal("service with an untrusted certificate received a request")
	}
	// Route the fixture hostname to the local TLS listener without DNS or proxies.
	tr := newTransport(false)
	tr.Proxy = nil
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	tr.TLSClientConfig = &tls.Config{RootCAs: roots}
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.com/v1/chat/completions", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := exchange(tr, req, checkProbe); err != nil || requests.Load() != 1 {
		t.Fatalf("trusted probe failed: %v", err)
	}
}

func TestProbeRejectsIncompleteResponses(t *testing.T) {
	for _, body := range []string{"", "{}", probeResponse + "{}", `{"choices":[{}]}`, `{"error":{"message":"secret"}}`, `{"choices":[{"message":{"content":" "}}]}`} {
		reader := &io.LimitedReader{R: strings.NewReader(body), N: maxResponseBytes + 1}
		if err := checkProbe(reader); !errors.Is(err, errResponse) {
			t.Error("invalid probe result accepted")
		}
	}
}

func TestModelFailuresArePrivateAndNotRetried(t *testing.T) {
	const confidential = "private-request-value"
	var logs strings.Builder
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		status, _ := strconv.Atoi(strings.Split(r.URL.Path, "/")[1])
		w.WriteHeader(status)
		io.WriteString(w, confidential)
	}))
	defer server.Close()
	for _, status := range []string{"401", "403", "429", "500"} {
		err := Stream(t.Context(), server.URL+"/"+status, "model", []byte(confidential), "", confidential, func(string) {
			t.Fatal("error body delivered as a reply")
		})
		if err == nil || strings.Contains(err.Error(), confidential) {
			t.Fatal("missing or unsafe HTTP failure")
		}
		for _, english := range []bool{false, true} {
			text := ErrorText(err, english)
			if !strings.Contains(text, status) || strings.Contains(text, confidential) || strings.Contains(ErrorText(errors.New(confidential), english), confidential) {
				t.Error("unsafe HTTP feedback")
			}
		}
	}
	if requests.Load() != 4 {
		t.Fatal("unexpected implicit retry")
	}
	if strings.Contains(logs.String(), confidential) {
		t.Error("credentials or request body entered logs")
	}
}

const (
	streamStop = `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}` + "\n\n"
	streamDone = "data: [DONE]\n\n"
)

func streamText(text string) string {
	return `data: {"choices":[{"delta":{"content":` + strconv.Quote(text) + `}}]}` + "\n\n"
}

func TestStreamSendsExactPromptAndDeliversText(t *testing.T) {
	const prompt = "  保留空格 & 换行\n<HOST_1>\n"
	const system = "Explain the selected output."
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request chatRequest
		if r.URL.Path != "/chat/completions" || r.Header.Get("Accept") != "text/event-stream" ||
			json.NewDecoder(r.Body).Decode(&request) != nil || !request.Stream || request.Model != "local" ||
			len(request.Messages) != 2 || request.Messages[0] != (chatMessage{"system", system}) || request.Messages[1] != (chatMessage{"user", prompt}) {
			t.Error("changed the approved prompt or streaming settings")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, ": keepalive\r\n\r\n")
		io.WriteString(w, `data: {"choices":[{"delta":{"role":"assistant"},"finish_reason":null}]}`+"\r\n\r\n")
		text := streamText("检查")
		split := strings.Index(text, "检") + 1
		io.WriteString(w, text[:split])
		w.(http.Flusher).Flush()
		io.WriteString(w, text[split:]+streamText("完成"))
		io.WriteString(w, streamStop+`data: {"choices":[],"usage":{}}`+"\n\n"+streamDone)
	}))
	defer server.Close()
	var deltas []string
	err := Stream(t.Context(), server.URL, "local", nil, system, prompt, func(text string) { deltas = append(deltas, text) })
	if err != nil || len(deltas) != 2 || deltas[0] != "检查" || deltas[1] != "完成" {
		t.Fatalf("unexpected stream %q, err=%v", deltas, err)
	}
}

func TestStreamRejectsIncompleteOrInvalidReplies(t *testing.T) {
	partial := streamText("第一段")
	for name, stream := range map[string]string{
		"empty":            streamStop + streamDone,
		"early EOF":        partial,
		"missing stop":     partial + streamDone,
		"missing done":     partial + streamStop,
		"late text":        partial + streamStop + streamText("extra") + streamDone,
		"length":           partial + strings.Replace(streamStop, "stop", "length", 1) + streamDone,
		"error JSON":       partial + `data: {"error":{"message":"private"}}` + "\n\n" + streamStop + streamDone,
		"error event":      partial + "event: error\n" + streamStop + streamDone,
		"invalid UTF-8":    partial + strings.Replace(streamText("ok"), "ok", "\xff", 1) + streamStop + streamDone,
		"invalid JSON":     partial + "data: {\n\n" + streamStop + streamDone,
		"tools":            partial + `data: {"choices":[{"delta":{"tool_calls":[{}]}}]}` + "\n\n" + streamStop + streamDone,
		"multiple choices": partial + `data: {"choices":[{},{}]}` + "\n\n" + streamStop + streamDone,
	} {
		t.Run(name, func(t *testing.T) {
			reader := &io.LimitedReader{R: iotest.OneByteReader(strings.NewReader(stream)), N: maxResponseBytes + 1}
			err := readStream(t.Context(), reader, func(text string) {
				if text != "第一段" {
					t.Error("delivered invalid delta")
				}
			})
			if !errors.Is(err, errResponse) {
				t.Errorf("invalid stream accepted, err=%v", err)
			}
		})
	}
}

func TestStreamSizeLimits(t *testing.T) {
	exact := strings.Repeat("界", MaxTextBytes/3) + "x"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		switch r.URL.Path {
		case "/answer/chat/completions":
			io.WriteString(w, streamText(exact)+streamText("x")+streamStop+streamDone)
		default:
			// Count the decoded stream, including comments, even with compression.
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			defer gz.Close()
			text := streamText(exact) + streamStop + streamDone
			padding := maxResponseBytes - len(text) - 2
			if r.URL.Path == "/large/chat/completions" {
				padding++
			}
			io.WriteString(gz, ":"+strings.Repeat(".", padding)+"\n"+text)
		}
	}))
	defer server.Close()
	for _, tc := range []struct {
		path, prompt string
		err          error
	}{
		{"/large-prompt", exact + "x", errPrompt},
		{"/exact", exact, nil},
		{"/answer", exact, errResponseLimit},
		{"/large", exact, errResponseLimit},
	} {
		var received strings.Builder
		err := Stream(t.Context(), server.URL+tc.path, "model", nil, "system", tc.prompt, func(text string) { received.WriteString(text) })
		if !errors.Is(err, tc.err) || received.Len() > MaxTextBytes || (tc.err == nil && received.String() != exact) {
			t.Fatalf("%s: received %d bytes, err=%v", tc.path, received.Len(), err)
		}
	}
	if requests.Load() != 3 {
		t.Fatal("unexpected request count at size limit")
	}
}

func TestStreamCancellationAndTimeout(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run("deadline="+strconv.FormatBool(timeout), func(t *testing.T) {
			released := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				if !timeout {
					io.WriteString(w, streamText("first")+streamText("late")+streamStop+streamDone)
				}
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					close(released)
				case <-time.After(3 * time.Second):
				}
			}))
			defer server.Close()
			want := context.Canceled
			timeoutAfter := 2 * time.Second
			if timeout {
				want = context.DeadlineExceeded
				timeoutAfter = 300 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), timeoutAfter)
			defer cancel()
			var got string
			err := Stream(ctx, server.URL, "example", nil, "", "question", func(delta string) {
				got += delta
				cancel()
			})
			if !errors.Is(err, want) || (!timeout && got != "first") || (timeout && got != "") {
				t.Fatalf("reply after cancellation or timeout: %q, err=%v", got, err)
			}
			select {
			case <-released:
			case <-time.After(time.Second):
				t.Error("response was not closed")
			}
		})
	}
}
