package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxTextBytes applies separately to the approved prompt and to the reply.
	MaxTextBytes     = 64 << 10
	maxResponseBytes = 2 << 20
	completionPath   = "/chat/completions"
)

type clientError struct {
	zh, en string
}

func (e *clientError) Error() string { return e.en }

var (
	errAddress       = &clientError{"请填写有效的 HTTPS 服务地址，HTTP 仅限本机回环。", "Enter a valid HTTPS base URL. HTTP requires a loopback address."}
	errSettings      = &clientError{"请检查模型名称和 API Key。", "Check the model name and API key."}
	errPrompt        = &clientError{"请检查输入内容，最多 64 KiB。", "Check the input text. The limit is 64 KiB."}
	errConnect       = &clientError{"连接模型服务失败，请检查地址和网络。", "Could not connect to the model service. Check the URL and network."}
	errResponse      = &clientError{"模型响应无效或未完成。", "Invalid or incomplete model response."}
	errResponseLimit = &clientError{"模型响应超过大小限制。", "Model response exceeds the size limit."}
)

// ErrorText only displays local messages. Transport errors and server-provided
// reason phrases can include addresses, credentials or echoed user content.
func ErrorText(err error, english bool) string {
	if err == nil {
		return ""
	}
	var message *clientError
	switch {
	case errors.Is(err, context.Canceled):
		message = &clientError{"已停止。", "Stopped."}
	case errors.Is(err, context.DeadlineExceeded):
		message = &clientError{"模型请求超时。", "Model request timed out."}
	case !errors.As(err, &message):
		message = &clientError{"模型请求失败。", "Model request failed."}
	}
	if english {
		return message.en
	}
	return message.zh
}

func statusError(code int) error {
	var message clientError
	switch {
	case code >= 300 && code < 400:
		message = clientError{"服务要求重定向，请核对地址。", "Redirect blocked. Check the base URL."}
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		message = clientError{"请检查 API Key 和模型访问权限。", "Check the API key and model access."}
	case code == http.StatusTooManyRequests:
		message = clientError{"服务已限流，请稍后重试。", "Rate limited. Try again later."}
	default:
		message = clientError{"模型服务请求失败。", "Model service request failed."}
	}
	status := " (HTTP " + strconv.Itoa(code) + ")"
	return &clientError{message.zh + status, message.en + status}
}

// NormalizeBaseURL returns the credential binding and whether the endpoint can
// be reached directly on loopback. DNS resolution never grants local access.
func NormalizeBaseURL(raw string) (canonical string, local bool, err error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil ||
		u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || strings.ContainsAny(raw, "?#") {
		return "", false, errAddress
	}
	host := strings.ToLower(u.Hostname())
	local = host == "localhost"
	if address, parseErr := netip.ParseAddr(host); parseErr == nil {
		if address.Zone() != "" || address.Is6() != strings.HasPrefix(u.Host, "[") {
			return "", false, errAddress
		}
		local = address.IsLoopback()
		host = address.String()
		if address.Is6() {
			host = "[" + host + "]"
		}
	} else if strings.ContainsAny(u.Host, "[]") || strings.ContainsAny(host, ":%") ||
		strings.Contains(host, "..") || strings.HasPrefix(host, ".") {
		return "", false, errAddress
	}
	if u.Scheme == "http" && !local {
		return "", false, errAddress
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", false, errAddress
		}
		if !(u.Scheme == "https" && n == 443 || u.Scheme == "http" && n == 80) {
			host += ":" + strconv.Itoa(int(n))
		}
	}
	// Reject ambiguous path separators and traversal rather than binding a key
	// to a different path after joining the Chat Completions suffix.
	if !utf8.ValidString(u.Path) || strings.ContainsAny(u.Path, "\\%?#") || strings.Contains(strings.ToLower(u.RawPath), "%2f") ||
		strings.IndexFunc(u.Path, unicode.IsControl) >= 0 || strings.Contains(u.Path, "//") {
		return "", false, errAddress
	}
	for segment := range strings.SplitSeq(u.Path, "/") {
		if segment == "." || segment == ".." {
			return "", false, errAddress
		}
	}
	u.Host = host
	u.RawPath = ""
	u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), completionPath)
	if strings.HasSuffix(u.Path, completionPath) {
		return "", false, errAddress
	}
	return u.String(), local, nil
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Stream   bool          `json:"stream"`
}

// TestConnection sends only a fixed probe, never terminal context.
func TestConnection(ctx context.Context, baseURL, model string, key []byte) error {
	probe := chatRequest{Model: model, Messages: []chatMessage{{Role: "user", Content: "Reply with OK."}}}
	return probe.send(ctx, baseURL, key, nil)
}

// Stream delivers text synchronously. Only a nil return marks the result as
// complete. The caller owns the key and can clear it after this call returns.
func Stream(ctx context.Context, baseURL, model string, key []byte, system, prompt string, onDelta func(string)) error {
	if len(prompt) > MaxTextBytes || !utf8.ValidString(prompt) || strings.TrimSpace(prompt) == "" || !utf8.ValidString(system) || onDelta == nil {
		return errPrompt
	}
	request := chatRequest{Model: model, Stream: true}
	if system != "" {
		request.Messages = append(request.Messages, chatMessage{Role: "system", Content: system})
	}
	request.Messages = append(request.Messages, chatMessage{Role: "user", Content: prompt})
	return request.send(ctx, baseURL, key, onDelta)
}

func newTransport(local bool) *http.Transport {
	// A fresh single-use connection avoids replay on a stale pooled socket.
	tr := &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: MaxTextBytes}
	if !local {
		tr.Proxy = http.ProxyFromEnvironment
		return tr
	}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, errAddress
		}
		if host == "localhost" {
			host = "127.0.0.1"
		}
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.IsLoopback() {
			return nil, errAddress
		}
		return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(host, port))
	}
	return tr
}

func (r chatRequest) send(ctx context.Context, baseURL string, key []byte, onDelta func(string)) error {
	canonical, local, err := NormalizeBaseURL(baseURL)
	if err != nil {
		return err
	}
	if strings.TrimSpace(r.Model) == "" || !utf8.ValidString(r.Model) || !utf8.Valid(key) || strings.IndexFunc(r.Model, unicode.IsControl) >= 0 ||
		bytes.IndexFunc(key, unicode.IsControl) >= 0 || bytes.IndexFunc(key, unicode.IsSpace) >= 0 {
		return errSettings
	}
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	body, err := json.Marshal(r)
	if err != nil {
		return errPrompt
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, canonical+completionPath, bytes.NewReader(body))
	if err != nil {
		return errAddress
	}
	req.Header.Set("Content-Type", "application/json")
	if r.Stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	if len(key) != 0 {
		req.Header.Set("Authorization", "Bearer "+string(key))
	}
	return exchange(newTransport(local), req, onDelta)
}

func exchange(transport *http.Transport, req *http.Request, onDelta func(string)) error {
	ctx := req.Context()
	if err := ctx.Err(); err != nil {
		return err
	}
	// A single RoundTrip returns redirects as responses without following them.
	defer transport.CloseIdleConnections()
	resp, err := transport.RoundTrip(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errConnect
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusError(resp.StatusCode)
	}
	body := &io.LimitedReader{R: resp.Body, N: maxResponseBytes + 1}
	if onDelta == nil {
		err = checkProbe(body)
	} else {
		err = readStream(ctx, body, onDelta)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if body.N == 0 {
		return errResponseLimit
	}
	return err
}

type assistantMessage struct {
	Role         string
	Content      string
	ToolCalls    []json.RawMessage `json:"tool_calls"`
	FunctionCall *json.RawMessage  `json:"function_call"`
}

func (m assistantMessage) textOnly() bool {
	return (m.Role == "" || m.Role == "assistant") && len(m.ToolCalls) == 0 && m.FunctionCall == nil
}

type completion struct {
	Error   *json.RawMessage
	Choices []struct {
		Index        int
		Delta        *assistantMessage
		Message      *assistantMessage
		FinishReason string `json:"finish_reason"`
	}
}

func checkProbe(body io.Reader) error {
	data, err := io.ReadAll(body)
	defer clear(data)
	var response completion
	if err != nil || !utf8.Valid(data) || json.Unmarshal(data, &response) != nil ||
		response.Error != nil || len(response.Choices) != 1 {
		return errResponse
	}
	choice := response.Choices[0]
	if choice.Message == nil || !choice.Message.textOnly() || strings.TrimSpace(choice.Message.Content) == "" ||
		(choice.FinishReason != "" && choice.FinishReason != "stop") {
		return errResponse
	}
	if len(choice.Message.Content) > MaxTextBytes {
		return errResponseLimit
	}
	return nil
}

func decodeDelta(data []byte, stopped bool) (string, bool, error) {
	var response completion
	if json.Unmarshal(data, &response) != nil || response.Error != nil || response.Choices == nil {
		return "", false, errResponse
	}
	if len(response.Choices) == 0 { // Optional usage-only chunk.
		return "", stopped, nil
	}
	if stopped || len(response.Choices) != 1 {
		return "", false, errResponse
	}
	choice := response.Choices[0]
	if choice.Index != 0 || choice.Message != nil || (choice.FinishReason != "" && choice.FinishReason != "stop") {
		return "", false, errResponse
	}
	stopped = choice.FinishReason == "stop"
	if stopped && choice.Delta == nil {
		return "", true, nil
	}
	if choice.Delta == nil || !choice.Delta.textOnly() {
		return "", false, errResponse
	}
	return choice.Delta.Content, stopped, nil
}

func readStream(ctx context.Context, body *io.LimitedReader, onDelta func(string)) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(nil, maxResponseBytes+1)
	var event []byte
	defer func() { clear(event[:cap(event)]) }()
	var total int
	var stopped bool
	for scanner.Scan() {
		if body.N == 0 {
			return errResponseLimit
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := scanner.Bytes()
		if !utf8.Valid(line) {
			return errResponse
		}
		if len(line) > 0 {
			field, value, _ := bytes.Cut(line, []byte(":"))
			switch string(field) {
			case "data":
				event = append(event, bytes.TrimPrefix(value, []byte(" "))...)
				event = append(event, '\n')
			case "event":
				if bytes.Equal(bytes.TrimSpace(value), []byte("error")) {
					return errResponse
				}
			case "", "id", "retry": // SSE comments and transport metadata.
			default:
				return errResponse
			}
			continue
		}
		if len(event) == 0 {
			continue
		}
		data := bytes.TrimSpace(event)
		event = event[:0]
		if bytes.Equal(data, []byte("[DONE]")) {
			if stopped && total > 0 {
				return nil
			}
			return errResponse
		}
		content, finished, err := decodeDelta(data, stopped)
		if err != nil {
			return err
		}
		stopped = finished
		total += len(content)
		if total > MaxTextBytes {
			return errResponseLimit
		}
		if content != "" {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			onDelta(content)
		}
	}
	return errResponse
}
