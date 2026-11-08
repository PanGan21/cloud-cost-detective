package ai

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// The fixed prompts of the capability test (section 5.8.1). They send no data of the workspace.
const (
	jsonTestQuestion = "What is the test value?"
	toolTestQuestion = "What is the test value? Call the tool get_test_value to get it."
	testToolName     = "get_test_value"
)

var (
	jsonTestEvidence = map[string]any{"E1": map[string]string{"label": "Test value", "value": "12.50 USD"}}
	toolTestResult   = map[string]any{"E1": map[string]string{"label": "Test value", "value": "42.17 USD"}}
)

// Test runs the capability test and stores its result, which sets the mode.
func (s *Service) Test(ctx context.Context) (ModelTest, error) {
	st, err := s.load(ctx)
	if err != nil {
		return ModelTest{}, err
	}
	if st.Model == "" {
		return ModelTest{}, domain.Errorf(domain.KindConflict, "Open Settings, enter the model name, and press Save and test model.",
			"The AI settings have no model name to test.")
	}
	key, err := s.apiKey(st)
	if err != nil {
		return ModelTest{}, err
	}
	p, err := newProvider(st.AssistantSettings, key, s.transport)
	if err != nil {
		return ModelTest{}, err
	}
	result := ModelTest{Mode: ModeNotAvailable, TestedAt: s.now()}
	var method JSONMethod
	method, result.JSONTest, err = jsonTest(ctx, p, st.AnswerTokens)
	if err != nil {
		return ModelTest{}, err
	}
	if !result.JSONTest.Passed {
		result.ToolTest = ModelTestStep{Reason: "Not run, because the JSON test failed."}
	} else {
		result.JSONMethod, result.Mode = method, ModeGuided
		if result.ToolTest, err = toolTest(ctx, p, method, st.AnswerTokens); err != nil {
			return ModelTest{}, err
		}
		if result.ToolTest.Passed {
			result.Mode = ModeTool
		}
	}
	now, err := s.load(ctx)
	if err != nil {
		return ModelTest{}, err
	}
	if now.Endpoint != st.Endpoint || now.Model != st.Model {
		return ModelTest{}, domain.Errorf(domain.KindConflict, "Test the model again.", "The AI settings changed during the test, so the tool did not store the result.")
	}
	now.Test = &result
	if err := s.save(ctx, now); err != nil {
		return ModelTest{}, err
	}
	return result, nil
}

// failedStep is a test step that the AI provider failed. Other errors, also a cancellation, stop the test.
func failedStep(err error) (ModelTestStep, error) {
	var p *providerError
	if errors.As(err, &p) {
		return ModelTestStep{Reason: p.Detail, Fix: p.Fix}, nil
	}
	return ModelTestStep{}, err
}

func testMessages(mode AssistantMode, u userMessage) ([]message, error) {
	text, err := u.text()
	if err != nil {
		return nil, err
	}
	return []message{{Role: "system", Content: systemPrompt(mode)}, {Role: "user", Content: text}}, nil
}

// jsonTest asks for an answer about E1 = 12.50 USD. It first sends
// response_format, and sends the prompt again without it when the AI provider answers 400.
func jsonTest(ctx context.Context, p *provider, answerTokens int) (JSONMethod, ModelTestStep, error) {
	msgs, err := testMessages(ModeGuided, userMessage{Question: jsonTestQuestion, Evidence: jsonTestEvidence})
	if err != nil {
		return "", ModelTestStep{}, err
	}
	method := JSONResponseFormat
	resp, _, err := p.chat(ctx, chatRequest{Messages: msgs, MaxTokens: answerTokens, ResponseFormat: &responseFormat{Type: "json_object"}})
	var pe *providerError
	if errors.As(err, &pe) && pe.Status == 400 {
		method = JSONPrompt
		resp, _, err = p.chat(ctx, chatRequest{Messages: msgs, MaxTokens: answerTokens})
	}
	if err != nil {
		step, err := failedStep(err)
		return "", step, err
	}
	reply, err := resp.reply()
	if err != nil {
		return "", ModelTestStep{Reason: "The AI provider sent a response with no answer.", Fix: notJSONFix}, nil
	}
	return method, checkTestAnswer(reply.Content, "12.50"), nil
}

const notJSONFix = "Use a model that gives JSON output, for example a larger model, then test it again."

// checkTestAnswer passes when the answer is valid and has a fact that cites E1 and, if want is set, contains want.
func checkTestAnswer(content, want string) ModelTestStep {
	a, err := parseAnswer(content)
	if err != nil {
		return ModelTestStep{Reason: "The model did not answer in the required format.", Fix: notJSONFix}
	}
	for _, f := range items(a.Facts) {
		cites := slices.ContainsFunc(f.Evidence, func(id string) bool { return normalizeID(id) == "E1" })
		if cites && strings.Contains(f.Text, want) {
			return ModelTestStep{Passed: true}
		}
	}
	reason := "The answer has no fact that cites E1."
	if want != "" {
		reason = "The answer has no fact that cites E1 and contains " + want + "."
	}
	return ModelTestStep{Reason: reason, Fix: notJSONFix}
}

// toolTest offers the tool get_test_value. The model must call it with valid
// JSON arguments, and then answer with a fact that cites E1 = 42.17 USD.
func toolTest(ctx context.Context, p *provider, method JSONMethod, answerTokens int) (ModelTestStep, error) {
	msgs, err := testMessages(ModeTool, userMessage{Question: toolTestQuestion})
	if err != nil {
		return ModelTestStep{}, err
	}
	req := chatRequest{Messages: msgs, MaxTokens: answerTokens, Tools: []toolDef{{Type: "function", Function: toolSpec{
		Name: testToolName, Description: "Returns the test value.", Parameters: json.RawMessage(`{"type":"object","properties":{}}`),
	}}}}
	if method == JSONResponseFormat {
		req.ResponseFormat = &responseFormat{Type: "json_object"}
	}
	resp, _, err := p.chat(ctx, req)
	if err != nil {
		return failedStep(err)
	}
	reply, err := resp.reply()
	if err != nil {
		return ModelTestStep{Reason: "The AI provider sent a response with no answer.", Fix: noToolsFix}, nil
	}
	i := slices.IndexFunc(reply.ToolCalls, func(c toolCall) bool { return c.Function.Name == testToolName })
	if i < 0 {
		return ModelTestStep{Reason: "The model did not call the tool " + testToolName + ".", Fix: noToolsFix}, nil
	}
	call := reply.ToolCalls[i]
	var args map[string]any
	if text := strings.TrimSpace(call.Function.args()); text != "" && json.Unmarshal([]byte(text), &args) != nil {
		return ModelTestStep{Reason: "The model called the tool with arguments that are not a JSON object.", Fix: noToolsFix}, nil
	}
	result, err := json.Marshal(toolTestResult)
	if err != nil {
		return ModelTestStep{}, err
	}
	req.Tools = nil
	req.Messages = append(msgs, message{Role: "assistant", Content: reply.Content, ToolCalls: []toolCall{call}},
		message{Role: "tool", ToolCallID: call.ID, Content: string(result)})
	resp, _, err = p.chat(ctx, req)
	if err != nil {
		return failedStep(err)
	}
	if reply, err = resp.reply(); err != nil {
		return ModelTestStep{Reason: "The AI provider sent a response with no answer.", Fix: noToolsFix}, nil
	}
	step := checkTestAnswer(reply.Content, "")
	if !step.Passed {
		step.Fix = noToolsFix
	}
	return step, nil
}

const noToolsFix = "Guided mode works without tool calls, so you need to do nothing. For tool mode, use a model that can call tools."
