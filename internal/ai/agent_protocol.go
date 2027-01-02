package ai

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// AgentInput is reconstructed for each approved round. Tools describe the
// current choices, Results contain only the approved call/result pairs.
type AgentInput struct {
	System, Prompt string
	Tools          []AgentTool
	Results        []AgentToolResult
}

type AgentTool struct {
	Name, Description string
}

type AgentToolResult struct {
	Call    AgentCall
	Content string
}

// The provider's ID is only used to pair messages, never as an operation ID.
type AgentCall struct {
	ID, Name string
}

type AgentReply struct {
	Text string
	Call *AgentCall
}

var (
	agentIDPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	agentNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// All resources are bound locally. An empty object is the only accepted
// argument, even on servers that ignore the advertised schema.
const emptyParameters = `{"type":"object","properties":{},"required":[],"additionalProperties":false}`

type agentDefinition struct {
	Type     string            `json:"type"`
	Function agentFunctionSpec `json:"function"`
}

type agentFunctionSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type agentFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type agentToolCall struct {
	Index    *int          `json:"index,omitempty"`
	ID       string        `json:"id"`
	Type     string        `json:"type"`
	Function agentFunction `json:"function"`
}

type agentMessage struct {
	Role       string          `json:"role"`
	Content    string          `json:"content,omitempty"`
	ToolCalls  []agentToolCall `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
}

type agentRequest struct {
	Model    string            `json:"model"`
	Stream   bool              `json:"stream"`
	Messages []agentMessage    `json:"messages"`
	Tools    []agentDefinition `json:"tools,omitempty"`
	Parallel *bool             `json:"parallel_tool_calls,omitempty"`
}

func (in AgentInput) request(model string) (agentRequest, error) {
	if strings.TrimSpace(in.Prompt) == "" || !utf8.ValidString(in.Prompt) || !utf8.ValidString(in.System) ||
		len(in.Prompt) > MaxTextBytes || len(in.System) > MaxTextBytes || len(in.Tools) > 128 || len(in.Results) > 8 {
		return agentRequest{}, errPrompt
	}
	r := agentRequest{Model: model, Stream: true}
	if in.System != "" {
		r.Messages = append(r.Messages, agentMessage{Role: "system", Content: in.System})
	}
	r.Messages = append(r.Messages, agentMessage{Role: "user", Content: in.Prompt})
	used := len(in.Prompt)
	ids := make(map[string]bool, len(in.Results))
	for _, result := range in.Results {
		call := result.Call
		used += len(call.Name) + len(call.ID) + len(result.Content)
		if used > MaxTextBytes || !agentIDPattern.MatchString(call.ID) || ids[call.ID] || !agentNamePattern.MatchString(call.Name) ||
			!utf8.ValidString(result.Content) || strings.TrimSpace(result.Content) == "" {
			return agentRequest{}, errPrompt
		}
		ids[call.ID] = true
		r.Messages = append(r.Messages,
			agentMessage{Role: "assistant", ToolCalls: []agentToolCall{{
				ID: call.ID, Type: "function", Function: agentFunction{Name: call.Name, Arguments: "{}"},
			}}},
			agentMessage{Role: "tool", ToolCallID: call.ID, Content: result.Content},
		)
	}
	if len(in.Tools) > 0 {
		r.Parallel = new(false)
	}
	names := make(map[string]bool, len(in.Tools))
	var schemaSize int
	for _, tool := range in.Tools {
		schemaSize += len(tool.Name) + len(tool.Description)
		if schemaSize > MaxTextBytes || !agentNamePattern.MatchString(tool.Name) || names[tool.Name] || !utf8.ValidString(tool.Description) {
			return agentRequest{}, errPrompt
		}
		names[tool.Name] = true
		r.Tools = append(r.Tools, agentDefinition{Type: "function", Function: agentFunctionSpec{
			Name: tool.Name, Description: tool.Description, Parameters: json.RawMessage(emptyParameters),
		}})
	}
	return r, nil
}

// AgentRound returns either the complete text or one validated tool choice.
// Deltas are for display only. The caller owns the key, as with Stream.
func AgentRound(ctx context.Context, baseURL, model string, key []byte, input AgentInput, onDelta func(string)) (AgentReply, error) {
	request, err := input.request(model)
	if err != nil {
		return AgentReply{}, err
	}
	var stream agentStream
	err = sendCompletion(ctx, baseURL, model, key, request, func(ctx context.Context, body *io.LimitedReader) error {
		return readEvents(ctx, body, func(event []byte) error {
			return stream.consume(ctx, event, onDelta)
		})
	})
	if err != nil {
		return AgentReply{}, err
	}
	return stream.reply(input)
}

type agentStream struct {
	text, arguments strings.Builder
	call            AgentCall
	calling         bool
	function        bool
	finish          string
}

// Ignore provider metadata on the envelope, but decode the selected delta
// strictly. JSON v2 rejects duplicate keys and lossy Unicode escapes.
func (s *agentStream) consume(ctx context.Context, event []byte, onDelta func(string)) error {
	var chunk struct {
		Error   *jsontext.Value `json:"error"`
		Choices []struct {
			Index        int             `json:"index"`
			Delta        jsontext.Value  `json:"delta"`
			Message      *jsontext.Value `json:"message"`
			FinishReason string          `json:"finish_reason"`
		} `json:"choices"`
	}
	if jsonv2.Unmarshal(event, &chunk) != nil || chunk.Error != nil || chunk.Choices == nil {
		return errResponse
	}
	if len(chunk.Choices) == 0 { // Optional usage-only chunk.
		return nil
	}
	if len(chunk.Choices) != 1 || s.finish != "" {
		return errResponse
	}
	choice := chunk.Choices[0]
	if choice.Index != 0 || choice.Message != nil {
		return errResponse
	}
	s.finish = choice.FinishReason
	if s.finish != "" && s.finish != "stop" && s.finish != "tool_calls" {
		return errResponse
	}
	if len(choice.Delta) == 0 && s.finish != "" {
		return nil
	}
	var delta struct {
		Role         string          `json:"role"`
		Content      string          `json:"content"`
		Refusal      *string         `json:"refusal"`
		FunctionCall *jsontext.Value `json:"function_call"`
		ToolCalls    []agentToolCall `json:"tool_calls"`
	}
	if choice.Delta.Kind() != '{' || jsonv2.Unmarshal(choice.Delta, &delta, jsonv2.RejectUnknownMembers(true)) != nil ||
		delta.Role != "" && delta.Role != "assistant" || delta.FunctionCall != nil || delta.Refusal != nil {
		return errResponse
	}
	if len(delta.ToolCalls) != 0 {
		if len(delta.ToolCalls) != 1 || s.text.Len() != 0 || delta.Content != "" {
			return errResponse
		}
		return s.addCall(delta.ToolCalls[0])
	}
	if delta.Content == "" {
		return nil
	}
	if s.calling {
		return errResponse
	}
	if s.text.Len()+len(delta.Content) > MaxTextBytes {
		return errResponseLimit
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.text.WriteString(delta.Content)
	if onDelta != nil {
		onDelta(delta.Content)
	}
	return nil
}

func (s *agentStream) addCall(part agentToolCall) error {
	if part.Index == nil || *part.Index != 0 || part.ID != "" && s.call.ID != "" || part.Type != "" && part.Type != "function" {
		return errResponse
	}
	s.calling = true
	if part.ID != "" {
		if !agentIDPattern.MatchString(part.ID) {
			return errResponse
		}
		s.call.ID = part.ID
	}
	s.function = s.function || part.Type == "function"
	if len(s.call.Name)+len(part.Function.Name) > 64 {
		return errResponse
	}
	s.call.Name += part.Function.Name
	if len(s.call.ID)+len(s.call.Name)+s.arguments.Len()+len(part.Function.Arguments) > MaxTextBytes {
		return errResponseLimit
	}
	s.arguments.WriteString(part.Function.Arguments)
	return nil
}

func (s *agentStream) reply(in AgentInput) (AgentReply, error) {
	if s.finish == "stop" && !s.calling && strings.TrimSpace(s.text.String()) != "" {
		return AgentReply{Text: s.text.String()}, nil
	}
	if s.finish != "tool_calls" || !s.function || s.call.ID == "" || !agentNamePattern.MatchString(s.call.Name) {
		return AgentReply{}, errResponse
	}
	var arguments map[string]jsontext.Value
	if jsonv2.Unmarshal([]byte(s.arguments.String()), &arguments) != nil || arguments == nil || len(arguments) != 0 {
		return AgentReply{}, errResponse
	}
	for _, previous := range in.Results {
		if previous.Call.ID == s.call.ID {
			return AgentReply{}, errResponse
		}
	}
	for _, available := range in.Tools {
		if available.Name == s.call.Name {
			return AgentReply{Call: &s.call}, nil
		}
	}
	return AgentReply{}, errResponse
}
