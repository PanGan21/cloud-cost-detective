// Package aitest is a fake AI provider for tests: an HTTP server that is
// compatible with the OpenAI chat-completions format. It plays a script of
// responses and records each request (section 10.4, rule 7).
package aitest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// ToolCall is one tool call in a scripted response.
type ToolCall struct {
	Name string
	// Arguments is the JSON text of the arguments.
	Arguments string
}

// Step is one scripted response.
type Step struct {
	// Content is the text of the assistant message.
	Content string
	// ToolCalls are the tool calls of the assistant message.
	ToolCalls []ToolCall
	// Status is an HTTP status other than 200, for example 401. The body is a short error.
	Status int
	// Delay makes the response slow.
	Delay time.Duration
	// Reply makes the response from the request body, when the response depends on the request.
	Reply func(body []byte) Step
}

// Text is a response with a text.
func Text(content string) Step { return Step{Content: content} }

// Calls is a response with tool calls.
func Calls(calls ...ToolCall) Step { return Step{ToolCalls: calls} }

// Status is a response with an HTTP error status.
func Status(code int) Step { return Step{Status: code} }

// Slow delays a response.
func Slow(d time.Duration, s Step) Step {
	s.Delay = d
	return s
}

// Request is one recorded request.
type Request struct {
	Path   string
	Header http.Header
	Body   []byte
}

// Messages returns the messages of the request body.
func (r Request) Messages() []Message {
	var body struct {
		Messages []Message `json:"messages"`
	}
	_ = json.Unmarshal(r.Body, &body)
	return body.Messages
}

// Message is one message of a request.
type Message struct {
	Role       string `json:"role"`
	Content    string `json:"content"`
	ToolCallID string `json:"tool_call_id"`
}

// Server is a running fake AI provider.
type Server struct {
	*httptest.Server
	mu       sync.Mutex
	script   []Step
	requests []Request
	// Repeat answers each request after the end of the script, when it is set.
	Repeat *Step
}

// New starts a fake AI provider with a script and stops it when the test ends.
func New(t testing.TB, steps ...Step) *Server {
	s := &Server{script: steps}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// NewTLS starts a fake AI provider with https.
func NewTLS(t testing.TB, steps ...Step) *Server {
	s := &Server{script: steps}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// Endpoint is the base URL to put in the AI settings.
func (s *Server) Endpoint() string { return s.URL + "/v1" }

// Push adds steps to the end of the script.
func (s *Server) Push(steps ...Step) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.script = append(s.script, steps...)
}

// Requests returns the recorded requests, oldest first.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// Left returns the number of steps that no request used yet.
func (s *Server) Left() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.script)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.requests = append(s.requests, Request{Path: r.URL.Path, Header: r.Header.Clone(), Body: body})
	var step Step
	switch {
	case len(s.script) > 0:
		step, s.script = s.script[0], s.script[1:]
	case s.Repeat != nil:
		step = *s.Repeat
	default:
		s.mu.Unlock()
		http.Error(w, `{"error":{"message":"the script of the fake AI provider has no more steps"}}`, http.StatusInternalServerError)
		return
	}
	s.mu.Unlock()
	if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
		http.Error(w, `{"error":{"message":"not found"}}`, http.StatusNotFound)
		return
	}
	if step.Reply != nil {
		step = step.Reply(body)
	}
	if step.Delay > 0 {
		select {
		case <-time.After(step.Delay):
		case <-r.Context().Done():
			return
		}
	}
	switch {
	case step.Status != 0:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(step.Status)
		fmt.Fprintf(w, `{"error":{"message":"fake error %d"}}`, step.Status)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(completion(step))
	}
}

func completion(step Step) map[string]any {
	msg := map[string]any{"role": "assistant", "content": step.Content}
	finish := "stop"
	if len(step.ToolCalls) > 0 {
		calls := make([]map[string]any, len(step.ToolCalls))
		for i, c := range step.ToolCalls {
			calls[i] = map[string]any{
				"id": fmt.Sprintf("call_%d", i+1), "type": "function",
				"function": map[string]any{"name": c.Name, "arguments": c.Arguments},
			}
		}
		msg["tool_calls"], finish = calls, "tool_calls"
	}
	return map[string]any{
		"id": "chatcmpl-fake", "object": "chat.completion", "model": "fake",
		"choices": []map[string]any{{"index": 0, "message": msg, "finish_reason": finish}},
	}
}

// Answer returns the JSON text of an answer with one fact that cites the evidence IDs.
func Answer(fact string, ids ...string) string {
	b, _ := json.Marshal(map[string]any{
		"facts":           []map[string]any{{"text": fact, "evidence": ids}},
		"possible_causes": []any{}, "unknowns": []string{}, "next_steps": []string{},
	})
	return string(b)
}

// PassingTest is the script of a capability test that passes both prompts, so the mode is tool.
func PassingTest() []Step {
	return []Step{
		Text(Answer("The test value is 12.50 USD.", "E1")),
		Calls(ToolCall{Name: "get_test_value", Arguments: "{}"}),
		Text(Answer("The test value is 42.17 USD.", "E1")),
	}
}

// GuidedTest is the script of a capability test where the model cannot call tools, so the mode is guided.
func GuidedTest() []Step {
	return []Step{
		Text(Answer("The test value is 12.50 USD.", "E1")),
		Text("I cannot call tools."),
	}
}

// Evidence returns the content of the user message of a request with the
// question, as JSON. It helps a Reply to answer from the evidence.
func Evidence(body []byte) map[string]any {
	var req struct {
		Messages []Message `json:"messages"`
	}
	if json.Unmarshal(body, &req) != nil {
		return nil
	}
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		if m.Role == "user" && strings.Contains(m.Content, `"question"`) {
			var out map[string]any
			if json.Unmarshal([]byte(m.Content), &out) == nil {
				return out
			}
		}
	}
	return nil
}
