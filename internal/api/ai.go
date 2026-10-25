package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/ai"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
)

// Package ai defines and fills the AI assistant types.
type (
	AssistantMode             = ai.AssistantMode
	JSONMethod                = ai.JSONMethod
	AssistantSettings         = ai.AssistantSettings
	AssistantSettingsResponse = ai.AssistantSettingsResponse
	AssistantStatus           = ai.AssistantStatus
	ModelTest                 = ai.ModelTest
	QuestionType              = ai.QuestionType
	QuestionPreviewRequest    = ai.QuestionPreviewRequest
	QuestionPreview           = ai.QuestionPreview
	AskRequest                = ai.AskRequest
	ConversationList          = ai.ConversationList
	Conversation              = ai.Conversation
	AnswerStatus              = ai.AnswerStatus
	AnswerResult              = ai.AnswerResult
	LogSource                 = ai.LogSource
	LogList                   = ai.LogList
	LogEntry                  = ai.LogEntry
	KeyStore                  = secrets.KeyStore
)

// APIKeyRequest stores the API key of the AI provider.
type APIKeyRequest struct {
	Key string `json:"key" doc:"The API key, at most 4096 bytes. The API never returns it, also not in an error."`
}

type aiSettingsInput struct{ Body AssistantSettings }
type aiSettingsOutput struct{ Body AssistantSettingsResponse }
type aiStatusOutput struct{ Body AssistantStatus }
type aiKeyInput struct{ Body APIKeyRequest }
type aiTestOutput struct{ Body ModelTest }
type aiPreviewInput struct{ Body QuestionPreviewRequest }
type aiPreviewOutput struct{ Body QuestionPreview }
type conversationListOutput struct{ Body ConversationList }
type conversationOutput struct{ Body Conversation }
type logListOutput struct{ Body LogList }
type logEntryOutput struct{ Body LogEntry }

type conversationPath struct {
	ID string `path:"id" doc:"The conversation ID."`
}

type askInput struct {
	ID   string `path:"id" doc:"The conversation ID."`
	Body AskRequest
}

type logPath struct {
	ID string `path:"id" doc:"The AI log row ID."`
}

type deleteLogInput struct {
	Permanent bool `query:"permanent" doc:"Remove the rows permanently at once, with no undo. ccd ai delete-log uses it."`
}

type listLogInput struct {
	Limit int `query:"limit" default:"100" minimum:"1" maximum:"1000" doc:"The number of rows, newest first."`
}

func registerAI(api huma.API, s *server) {
	huma.Register(api, operation(http.MethodGet, "/ai/status", "get-ai-status", "AI assistant",
		"Get the state of the AI assistant",
		"Tells whether the assistant is ready, where questions go, and whether the next question needs consent. The assistant is ready when it is on and the capability test found the mode tool or guided.", nil),
		s.getAIStatus)
	huma.Register(api, operation(http.MethodGet, "/ai/settings", "get-ai-settings", "AI assistant",
		"Get the AI settings",
		"The AI settings, the stored result of the capability test, and the store of the API key. The API never returns the key.", nil),
		s.getAISettings)
	huma.Register(api, operation(http.MethodPut, "/ai/settings", "update-ai-settings", "AI assistant",
		"Change the AI settings",
		"Replaces all AI settings. A change to the endpoint or the model clears the stored test result and ends the open conversations. The assistant can change from off to on only after the capability test passed. An endpoint that is not local must use https.", []int{http.StatusConflict, http.StatusUnprocessableEntity}),
		s.updateAISettings)
	huma.Register(api, operation(http.MethodPut, "/ai/key", "set-ai-key", "AI assistant",
		"Store the API key",
		"Stores the API key in the OS keychain, or in secrets.yaml (permission 0600) in the workspace when no keychain is available. It clears the stored test result. A key from the environment variable CCD_SECRET_AI_API_KEY cannot change: that gives 409.", []int{http.StatusConflict, http.StatusUnprocessableEntity}),
		s.setAIKey)
	huma.Register(api, operation(http.MethodDelete, "/ai/key", "delete-ai-key", "AI assistant",
		"Delete the API key",
		"Removes the API key from the keychain and from secrets.yaml. It clears the stored test result. The API cannot delete a key from the environment: that gives 409.", []int{http.StatusConflict}),
		s.deleteAIKey)
	huma.Register(api, operation(http.MethodPost, "/ai/provider/test", "test-ai-provider", "AI assistant",
		"Test the model",
		"Runs the capability test with two fixed prompts and stores the result. The result sets the mode: tool, guided, or not_available. The prompts send no data of the workspace. A failed test is a result, not an error.", []int{http.StatusConflict}),
		s.testAIProvider)
	huma.Register(api, operation(http.MethodPost, "/ai/preview", "preview-ai-question", "AI assistant",
		"Preview a question",
		"Shows what a question sends: the question with stand-in names, and in guided mode the exact evidence bundle, or in tool mode what each tool can send. It sends nothing to the AI provider and stores nothing. 409 when the assistant is not ready.", []int{http.StatusConflict, http.StatusNotFound, http.StatusUnprocessableEntity}),
		s.previewAIQuestion)
	huma.Register(api, created(operation(http.MethodPost, "/ai/conversations", "create-ai-conversation", "AI assistant",
		"Start a conversation",
		"Starts a new, empty conversation with the current endpoint, model, and mode. 409 when the assistant is not ready.", []int{http.StatusConflict})),
		s.createConversation)
	huma.Register(api, operation(http.MethodGet, "/ai/conversations", "list-ai-conversations", "AI assistant",
		"List conversations",
		"The conversations, newest first, with no turns.", nil),
		s.listConversations)
	huma.Register(api, operation(http.MethodGet, "/ai/conversations/{id}", "get-ai-conversation", "AI assistant",
		"Get a conversation",
		"The questions and answers of a conversation, oldest first.", []int{http.StatusNotFound}),
		s.getConversation)
	huma.Register(api, accepted(operation(http.MethodPost, "/ai/conversations/{id}/ask", "ask-ai", "AI assistant",
		"Ask a question",
		"Starts a job of kind ai_answer. The job messages are the steps \"Getting evidence\", \"Waiting for the model\", and \"Validating the answer\". The result of the job (field ai_answer) holds the answer. 409 with the type consent-required when the endpoint needs consent: send accept_provider true after the user accepts. Other 409 answers: the assistant is not ready, or a question of the conversation runs. Also, the conversation has 10 questions, or a change to the endpoint, the model, or the mode ended it.", []int{http.StatusConflict, http.StatusNotFound, http.StatusUnprocessableEntity})),
		s.askAI)
	huma.Register(api, operation(http.MethodGet, "/ai/log", "list-ai-log", "AI assistant",
		"List the AI log",
		"The AI log rows, newest first, with no request and response bodies. Each row is one question or one report paragraph. The tool never deletes rows automatically.", []int{http.StatusUnprocessableEntity}),
		s.listAILog)
	huma.Register(api, operation(http.MethodGet, "/ai/log/{id}", "get-ai-log-entry", "AI assistant",
		"Get an AI log row",
		"One row with the exact request and response bodies. The request bodies are redacted, and the log never stores headers.", []int{http.StatusNotFound}),
		s.getAILogEntry)
	huma.Register(api, operation(http.MethodDelete, "/ai/log", "delete-ai-log", "AI assistant",
		"Delete the AI log",
		"Deletes all rows of the AI log and all conversations. POST /ai/log/restore undoes the delete until the next delete of the AI log or the next server start (ccd start). With permanent true, the rows go permanently at once. The map of stand-in names stays. 409 while a question runs.", []int{http.StatusConflict}),
		s.deleteAILog)
	huma.Register(api, operation(http.MethodPost, "/ai/log/restore", "restore-ai-log", "AI assistant",
		"Restore the deleted AI log",
		"Undoes the latest delete of the AI log and the conversations. The answer is the AI log. 409 when there is no delete to undo.", []int{http.StatusConflict}),
		s.restoreAILog)
}

func (s *server) getAIStatus(ctx context.Context, _ *struct{}) (*aiStatusOutput, error) {
	out, err := s.AI.Status(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	return &aiStatusOutput{Body: out}, nil
}

func (s *server) getAISettings(ctx context.Context, _ *struct{}) (*aiSettingsOutput, error) {
	out, err := s.AI.Settings(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	return &aiSettingsOutput{Body: out}, nil
}

func (s *server) updateAISettings(ctx context.Context, in *aiSettingsInput) (*aiSettingsOutput, error) {
	out, err := s.AI.UpdateSettings(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	return &aiSettingsOutput{Body: out}, nil
}

func (s *server) setAIKey(ctx context.Context, in *aiKeyInput) (*aiSettingsOutput, error) {
	out, err := s.AI.SetKey(ctx, in.Body.Key)
	if err != nil {
		return nil, problemOf(err)
	}
	return &aiSettingsOutput{Body: out}, nil
}

func (s *server) deleteAIKey(ctx context.Context, _ *struct{}) (*aiSettingsOutput, error) {
	out, err := s.AI.DeleteKey(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	return &aiSettingsOutput{Body: out}, nil
}

func (s *server) testAIProvider(ctx context.Context, _ *struct{}) (*aiTestOutput, error) {
	out, err := s.AI.Test(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	return &aiTestOutput{Body: out}, nil
}

func (s *server) previewAIQuestion(ctx context.Context, in *aiPreviewInput) (*aiPreviewOutput, error) {
	out, err := s.AI.Preview(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	return &aiPreviewOutput{Body: out}, nil
}

func (s *server) createConversation(ctx context.Context, _ *struct{}) (*conversationOutput, error) {
	out, err := s.AI.CreateConversation(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	return &conversationOutput{Body: out}, nil
}

func (s *server) listConversations(ctx context.Context, _ *struct{}) (*conversationListOutput, error) {
	out, err := s.AI.Conversations(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	return &conversationListOutput{Body: out}, nil
}

func (s *server) getConversation(ctx context.Context, in *conversationPath) (*conversationOutput, error) {
	out, err := s.AI.Conversation(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	return &conversationOutput{Body: out}, nil
}

func (s *server) askAI(ctx context.Context, in *askInput) (*jobAcceptedOutput, error) {
	j, err := s.AI.Ask(ctx, in.ID, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	return accepted202(j), nil
}

func (s *server) listAILog(ctx context.Context, in *listLogInput) (*logListOutput, error) {
	out, err := s.AI.Log(ctx, in.Limit)
	if err != nil {
		return nil, problemOf(err)
	}
	return &logListOutput{Body: out}, nil
}

func (s *server) getAILogEntry(ctx context.Context, in *logPath) (*logEntryOutput, error) {
	out, err := s.AI.LogEntry(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	return &logEntryOutput{Body: out}, nil
}

func (s *server) deleteAILog(ctx context.Context, in *deleteLogInput) (*struct{}, error) {
	if err := s.AI.DeleteLog(ctx, in.Permanent); err != nil {
		return nil, problemOf(err)
	}
	return &struct{}{}, nil
}

func (s *server) restoreAILog(ctx context.Context, _ *struct{}) (*logListOutput, error) {
	out, err := s.AI.RestoreLog(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	return &logListOutput{Body: out}, nil
}
