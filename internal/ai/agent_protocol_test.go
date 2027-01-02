package ai

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func agentEvent(delta string) string {
	return `data: {"choices":[{"index":0,"delta":` + delta + `}]}` + "\n\n"
}

func agentCallEvent(call string) string {
	return agentEvent(`{"tool_calls":[` + call + `]}`)
}

const (
	resourceCall = `{"index":0,"id":"call_2","type":"function","function":{"name":"resources","arguments":"{}"}}`
	toolStop     = `data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n"
)

func TestAgentRoundRebuildsOnlyApprovedPairs(t *testing.T) {
	input := AgentInput{
		System: "Choose one approved check.", Prompt: "  检查 <H1>\n",
		Tools: []AgentTool{{Name: "resources", Description: "Sample CPU usage"}},
		Results: []AgentToolResult{
			{Call: AgentCall{ID: "call_0", Name: "service"}, Content: `{"ok":true}`},
			{Call: AgentCall{ID: "call_1", Name: "log"}, Content: `{"http_502":1}`},
		},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request agentRequest
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture" ||
			r.Header.Get("Accept") != "text/event-stream" || json.NewDecoder(r.Body).Decode(&request) != nil || request.Model != "local" || !request.Stream ||
			request.Parallel == nil || *request.Parallel || len(request.Messages) != 6 || len(request.Tools) != 1 {
			t.Error("invalid request")
			return
		}
		tool := request.Tools[0]
		if tool.Type != "function" || tool.Function.Name != "resources" || tool.Function.Description != input.Tools[0].Description || string(tool.Function.Parameters) != emptyParameters {
			t.Error("missing bounded tool schema")
		}
		messages := request.Messages
		if messages[0].Role != "system" || messages[0].Content != input.System || messages[1].Role != "user" || messages[1].Content != input.Prompt {
			t.Error("approved messages changed")
		}
		for i, result := range input.Results {
			assistant, response := messages[2+i*2], messages[3+i*2]
			if assistant.Role != "assistant" || assistant.Content != "" || len(assistant.ToolCalls) != 1 || response.Role != "tool" || response.Content != result.Content || response.ToolCallID != result.Call.ID {
				t.Error("bad call/result pair")
				return
			}
			call := assistant.ToolCalls[0]
			if call.Type != "function" || call.ID != result.Call.ID || call.Index != nil || call.Function.Name != result.Call.Name || call.Function.Arguments != "{}" {
				t.Error("bad reconstructed call")
			}
		}
		io.WriteString(w, agentEvent(`{"role":"assistant","content":null}`))
		io.WriteString(w, agentCallEvent(`{"index":0,"id":"call_2","type":"function","function":{"name":"res","arguments":""}}`))
		io.WriteString(w, agentCallEvent(`{"index":0,"function":{"name":"ources","arguments":"{"}}`))
		io.WriteString(w, agentCallEvent(`{"index":0,"function":{"arguments":" }"}}`))
		io.WriteString(w, toolStop+`data: {"choices":[],"usage":{}}`+"\n\n"+streamDone)
	}))
	defer server.Close()
	reply, err := AgentRound(t.Context(), server.URL+"/v1/", "local", []byte("fixture"), input, func(string) { t.Fatal("tool data shown as text") })
	if err != nil || reply.Text != "" || reply.Call == nil || *reply.Call != (AgentCall{ID: "call_2", Name: "resources"}) {
		t.Fatalf("unexpected tool reply %+v: %v", reply, err)
	}
}

func TestAgentRoundRejectsInvalidInputBeforeSending(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer server.Close()
	valid := AgentToolResult{Call: AgentCall{ID: "id", Name: "resources"}, Content: "{}"}
	for _, input := range []AgentInput{
		{Prompt: "\xff"}, {Prompt: " "}, {Prompt: strings.Repeat("x", MaxTextBytes), Results: []AgentToolResult{valid}},
		{Prompt: "task", Tools: []AgentTool{{Name: "run now"}}},
		{Prompt: "task", Tools: []AgentTool{{Name: "log"}, {Name: "log"}}},
		{Prompt: "task", Results: []AgentToolResult{valid, valid}},
		{Prompt: "task", Results: []AgentToolResult{{Call: AgentCall{ID: "id\n", Name: "log"}, Content: "{}"}}},
		{Prompt: "task", Results: []AgentToolResult{{Call: valid.Call, Content: "\xff"}}},
	} {
		reply, err := AgentRound(t.Context(), server.URL, "local", nil, input, nil)
		if !errors.Is(err, errPrompt) || reply != (AgentReply{}) {
			t.Fatalf("invalid input accepted: %v", err)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("sent %d invalid requests", requests.Load())
	}
}

func TestAgentRoundRejectsIncompleteOrAmbiguousCalls(t *testing.T) {
	call := agentCallEvent(resourceCall)
	response := call + toolStop + streamDone
	replace := func(old, value string) string { return strings.Replace(response, old, value, 1) }
	for name, stream := range map[string]string{
		"no finish":             call + streamDone,
		"no done":               call + toolStop,
		"no type":               replace(`"type":"function",`, ""),
		"text finish":           call + streamStop + streamDone,
		"missing call":          toolStop + streamDone,
		"incomplete":            call,
		"wrong function":        replace("resources", "other"),
		"bad ID":                replace("call_2", "call\t2"),
		"missing ID":            replace("call_2", ""),
		"reused ID":             replace("call_2", "previous"),
		"long ID":               replace("call_2", strings.Repeat("i", 129)),
		"late call":             call + toolStop + call + streamDone,
		"multiple calls":        agentCallEvent(resourceCall+","+resourceCall) + toolStop + streamDone,
		"second ID":             call + agentCallEvent(`{"index":0,"id":"another"}`) + toolStop + streamDone,
		"missing index":         replace(`{"index":0,"id"`, `{"id"`),
		"second index":          replace(`{"index":0,"id"`, `{"index":1,"id"`),
		"mixed text":            streamText("ok") + response,
		"trailing text":         call + streamText("ok") + toolStop + streamDone,
		"same chunk text":       replace(`"tool_calls":`, `"content":"ok","tool_calls":`),
		"multiple choices":      replace(`"choices":[`, `"choices":[{},`),
		"duplicate root":        replace(`"choices":`, `"choices":[],"choices":`),
		"duplicate key":         replace(`"name":`, `"na\u006de":"run","name":`),
		"case alias":            replace(`"name":`, `"Name":"run","name":`),
		"unknown field":         replace(`"name":`, `"shell":"run","name":`),
		"invalid UTF-8":         replace("resources", "\xff"),
		"unpaired surrogate":    replace("resources", `resourc\ud800es`),
		"legacy":                agentEvent(`{"function_call":{}}`) + response,
		"invalid argument type": replace(`"arguments":"{}"`, `"arguments":{}`),
		"null arguments":        replace(`"{}"`, `"null"`),
		"truncated arguments":   replace(`"{}"`, `"{"`),
		"extra arguments":       replace(`"{}"`, `"{\"host\":\"B\"}"`),
		"trailing object":       replace(`"{}"`, `"{}{}"`),
		"oversized arguments":   replace(`"{}"`, `"{`+strings.Repeat(" ", MaxTextBytes)+`}"`),
		"oversized text":        streamText(strings.Repeat("x", MaxTextBytes)) + streamText("x") + streamStop + streamDone,
		"refusal":               agentEvent(`{"refusal":"denied"}`) + response,
		"malformed JSON":        "data: {\n\n" + response,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, stream) }))
			defer server.Close()
			input := AgentInput{Prompt: "task", Tools: []AgentTool{{Name: "resources"}}, Results: []AgentToolResult{{Call: AgentCall{ID: "previous", Name: "log"}, Content: "{}"}}}
			reply, err := AgentRound(t.Context(), server.URL, "local", nil, input, nil)
			if err == nil || reply != (AgentReply{}) {
				t.Fatalf("unexpected action %+v: %v", reply, err)
			}
		})
	}
}

func TestAgentRoundTextAndCancellation(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run("stop="+strconv.FormatBool(stop), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				first := streamText("检查")
				split := strings.Index(first, "检") + 1
				io.WriteString(w, first[:split])
				w.(http.Flusher).Flush()
				io.WriteString(w, first[split:]+streamText("完成")+streamStop+streamDone)
			}))
			defer server.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var got string
			reply, err := AgentRound(ctx, server.URL, "local", nil, AgentInput{Prompt: "task"}, func(s string) {
				got += s
				if stop {
					cancel()
				}
			})
			if stop {
				if !errors.Is(err, context.Canceled) || got != "检查" || reply != (AgentReply{}) {
					t.Fatalf("late response after stop: %q %v", got, err)
				}
			} else if err != nil || got != "检查完成" || reply.Text != got || reply.Call != nil {
				t.Fatalf("text model failed: %+v %v", reply, err)
			}
		})
	}
}

func TestAgentRoundCancelledBeforeToolCompletion(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, agentCallEvent(resourceCall)+toolStop)
		w.(http.Flusher).Flush()
		close(started)
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
			t.Error("client did not close the response")
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	go func() {
		select {
		case <-started:
			cancel()
		case <-ctx.Done():
		}
	}()
	reply, err := AgentRound(ctx, server.URL, "local", nil, AgentInput{Prompt: "task", Tools: []AgentTool{{Name: "resources"}}}, nil)
	if !errors.Is(err, context.Canceled) || reply != (AgentReply{}) {
		t.Fatalf("cancelled tool escaped: %+v %v", reply, err)
	}
}

func TestAgentRoundUnavailableToolsAndRemoteFailure(t *testing.T) {
	const confidential = "private-value"
	var requests atomic.Int32
	failure := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var request agentRequest
		if json.NewDecoder(r.Body).Decode(&request) == nil && len(request.Tools) == 0 {
			io.WriteString(w, streamText("answer")+streamStop+streamDone)
			return
		}
		http.Error(w, confidential, http.StatusBadRequest)
	})
	server := httptest.NewServer(failure)
	defer server.Close()
	input := AgentInput{Prompt: confidential, Tools: []AgentTool{{Name: "resources"}}}
	reply, err := AgentRound(t.Context(), server.URL, "test", []byte(confidential), input, nil)
	if err == nil || reply != (AgentReply{}) || strings.Contains(err.Error(), confidential) || requests.Load() != 1 {
		t.Fatalf("bad fallback on unsupported tools: %v", err)
	}
	var answer string
	err = Stream(t.Context(), server.URL, "test", nil, "", "ask", func(delta string) { answer += delta })
	if err != nil || requests.Load() != 2 || answer != "answer" {
		t.Fatalf("manual Ask after tool rejection: %q, %v", answer, err)
	}
	// Exercise the same remote HTTPS transport without reaching an external service.
	remote := httptest.NewTLSServer(failure)
	defer remote.Close()
	request, err := input.request("test")
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	req, tr, err := newModelRequest(t.Context(), "https://example.com/v1", []byte(confidential), http.MethodPost, completionPath, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(remote.Certificate())
	tr.Proxy = nil
	tr.TLSClientConfig = &tls.Config{RootCAs: roots}
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, remote.Listener.Addr().String())
	}
	err = exchange(tr, req, func(*io.LimitedReader) error {
		t.Fatal("error body delivered to agent")
		return nil
	})
	if err == nil || requests.Load() != 3 || strings.Contains(ErrorText(err, true), confidential) || !strings.Contains(ErrorText(err, false), "400") {
		t.Fatalf("remote failure echoed or retried: %v", err)
	}
}
