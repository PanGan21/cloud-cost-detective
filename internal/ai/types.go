package ai

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
)

// AssistantMode is how the assistant works with a model (section 5.8.1).
type AssistantMode string

const (
	// ModeTool: the model selects the tools.
	ModeTool AssistantMode = "tool"
	// ModeGuided: the assistant selects the evidence for each type of question, and the model only writes the answer.
	ModeGuided AssistantMode = "guided"
	// ModeNotAvailable: the model cannot give answers in the required format.
	ModeNotAvailable AssistantMode = "not_available"
	// ModeNotTested: the tool has no capability test result for the endpoint, the model, and the key.
	ModeNotTested AssistantMode = "not_tested"
)

func (AssistantMode) Values() []AssistantMode {
	return []AssistantMode{ModeTool, ModeGuided, ModeNotAvailable, ModeNotTested}
}

// ready reports whether the mode can answer questions.
func (m AssistantMode) ready() bool { return m == ModeTool || m == ModeGuided }

// JSONMethod is how the assistant asks the model for JSON.
type JSONMethod string

const (
	// JSONResponseFormat sends response_format {"type":"json_object"}.
	JSONResponseFormat JSONMethod = "response_format"
	// JSONPrompt asks for JSON in the prompt only, because the AI provider answered 400 to response_format.
	JSONPrompt JSONMethod = "prompt"
)

func (JSONMethod) Values() []JSONMethod { return []JSONMethod{JSONResponseFormat, JSONPrompt} }

// AssistantSettings are the AI settings (section 5.8.1). PUT /ai/settings
// replaces all of them. PUT ignores other fields, so that a client can send
// back the body of GET /ai/settings with its read-only fields.
type AssistantSettings struct {
	_ struct{} `additionalProperties:"true"`

	Enabled               bool     `json:"enabled" doc:"The assistant is on. It can change from false to true only after the capability test passed for the endpoint, the model, and the key. The default is false."`
	Endpoint              string   `json:"endpoint" minLength:"1" maxLength:"2000" doc:"The base URL of an API that is compatible with the OpenAI chat-completions format, for example http://127.0.0.1:11434/v1 for Ollama. An endpoint that is not local must use https."`
	Model                 string   `json:"model" maxLength:"200" doc:"The model name, for example \"llama3.1:8b\". The capability test and the questions need it."`
	ShareAccountIDs       bool     `json:"share_account_ids" doc:"Send real account IDs to the AI provider. When false, they go as stand-in names such as account-1. The default is false."`
	ShareResourceIDs      bool     `json:"share_resource_ids" doc:"Send real resource IDs and names to the AI provider. When false, they go as stand-in names such as resource-17. The default is false."`
	TagKeys               []string `json:"tag_keys" maxItems:"50" doc:"The tag keys that go to the AI provider. The comparison ignores case. The default is env, environment, team, project, app, and application."`
	AskBeforeNewProvider  bool     `json:"ask_before_new_provider" doc:"Ask for consent before the first question to a new hosted endpoint. The default is true."`
	ContextTokens         int      `json:"context_tokens" minimum:"2048" maximum:"2000000" doc:"The context size of the model in tokens. The default is 8192."`
	AnswerTokens          int      `json:"answer_tokens" minimum:"256" maximum:"100000" doc:"The largest answer in tokens. It must be less than half of context_tokens. The default is 1024."`
	RequestTimeoutSeconds int      `json:"request_timeout_seconds" minimum:"5" maximum:"600" doc:"The time limit of one request to the AI provider. The default is 120."`
}

// ModelTest is the stored result of the capability test (section 5.8.1).
type ModelTest struct {
	Mode       AssistantMode `json:"mode" doc:"tool, guided, or not_available."`
	JSONMethod JSONMethod    `json:"json_method,omitempty" doc:"How the assistant asks for JSON. Absent when the JSON test failed."`
	TestedAt   time.Time     `json:"tested_at"`
	JSONTest   ModelTestStep `json:"json_test" doc:"The model must return a valid answer that cites E1 and contains 12.50."`
	ToolTest   ModelTestStep `json:"tool_test" doc:"The model must call get_test_value with valid JSON arguments and then return a valid answer that cites E1."`
}

// ModelTestStep is the result of one test prompt.
type ModelTestStep struct {
	Passed bool   `json:"passed"`
	Reason string `json:"reason,omitempty" doc:"Why the step failed, in plain words. Absent when it passed."`
	Fix    string `json:"fix,omitempty" doc:"How to fix the failure."`
}

// AssistantSettingsResponse is the AI settings with the stored test result and the state of the API key.
type AssistantSettingsResponse struct {
	AssistantSettings
	Test            *ModelTest       `json:"test,omitempty" doc:"The result of the last capability test. Absent when no test ran since the last change to the endpoint, the model, or the key."`
	APIKeySet       bool             `json:"api_key_set" doc:"True when an API key is stored or set in the environment. The API never returns the key."`
	APIKeyStore     secrets.KeyStore `json:"api_key_store" doc:"The store that holds the API key: env (the variable CCD_SECRET_AI_API_KEY), keychain, file (secrets.yaml in the workspace), or none."`
	APIKeyNote      string           `json:"api_key_note,omitempty" doc:"Why secrets.yaml holds the key and not the keychain, for example a key that is too long for the macOS keychain."`
	APIKeyOtherHost bool             `json:"api_key_other_host" doc:"True when the stored API key is for another endpoint: another scheme, host, port, or path. The tool then never sends it. A key from the environment is never for another endpoint."`
}

// AssistantStatus tells whether the assistant can answer questions, and where the questions go.
type AssistantStatus struct {
	Ready           bool             `json:"ready" doc:"True when the assistant is on and the mode is tool or guided."`
	Enabled         bool             `json:"enabled"`
	Local           bool             `json:"local" doc:"True when the endpoint host is localhost or a loopback address. A local endpoint keeps all data on this computer."`
	EndpointHost    string           `json:"endpoint_host" doc:"The host of the endpoint, with the port when it has one, for example \"api.example.com\" or \"127.0.0.1:11434\"."`
	Model           string           `json:"model"`
	Mode            AssistantMode    `json:"mode"`
	TestedAt        *time.Time       `json:"tested_at,omitempty" doc:"When the capability test ran. Absent when the mode is not_tested."`
	APIKeyStore     secrets.KeyStore `json:"api_key_store"`
	APIKeyNote      string           `json:"api_key_note,omitempty" doc:"Why secrets.yaml holds the key and not the keychain, for example a key that is too long for the macOS keychain."`
	APIKeyOtherHost bool             `json:"api_key_other_host" doc:"True when the stored API key is for another endpoint: another scheme, host, port, or path. The tool then never sends it. A key from the environment is never for another endpoint."`
	ConsentNeeded   bool             `json:"consent_needed" doc:"True when the next question needs consent for the endpoint (section 5.8.3)."`
	Reason          string           `json:"reason,omitempty" doc:"Why the assistant is not ready, in plain words. Absent when it is ready."`
	Fix             string           `json:"fix,omitempty" doc:"How to make the assistant ready."`
}

// QuestionType is the type of a question in guided mode (section 5.8.1).
type QuestionType string

const (
	QuestionFinding     QuestionType = "finding"
	QuestionSavings     QuestionType = "savings"
	QuestionUnitCost    QuestionType = "unit_cost"
	QuestionMissingData QuestionType = "missing_data"
	QuestionIncrease    QuestionType = "increase"
	QuestionPriority    QuestionType = "priority"
	QuestionBreakdown   QuestionType = "breakdown"
	QuestionGeneral     QuestionType = "general"
)

func (QuestionType) Values() []QuestionType {
	return []QuestionType{QuestionFinding, QuestionSavings, QuestionUnitCost, QuestionMissingData, QuestionIncrease, QuestionPriority, QuestionBreakdown, QuestionGeneral}
}

// QuestionPreviewRequest is a question to preview before it goes to the AI provider.
type QuestionPreviewRequest struct {
	Question   string `json:"question" minLength:"1" maxLength:"500" doc:"The question of the user."`
	FindingKey string `json:"finding_key,omitempty" doc:"The finding on the screen, when the user asks on a finding page."`
}

// QuestionPreview shows what a question sends to the AI provider. The server sends nothing and stores nothing.
type QuestionPreview struct {
	EndpointHost  string        `json:"endpoint_host"`
	Local         bool          `json:"local"`
	ConsentNeeded bool          `json:"consent_needed" doc:"True when the question needs consent for the endpoint. Send it with accept_provider true after the user accepts."`
	Mode          AssistantMode `json:"mode"`
	Question      string        `json:"question" doc:"The question as it goes to the AI provider: known account IDs, resource IDs, and resource names are stand-in names."`
	QuestionType  QuestionType  `json:"question_type,omitempty" doc:"Guided mode: the type of the question."`
	Sends         []string      `json:"sends" doc:"What the question sends, one plain line for each part, for example \"Totals, not single records, by service (14 rows)\"."`
	NotSent       []string      `json:"not_sent" doc:"What the question does not send, one plain line for each part, for example \"Billing rows\"."`
	Evidence      string        `json:"evidence,omitempty" doc:"Guided mode: the exact evidence bundle as JSON text. Absent in tool mode, because the model selects the tools."`
	Tools         []ToolInfo    `json:"tools" doc:"Tool mode: the tools that the model can call and what each one can send. Empty in guided mode."`
	FixedAnswer   string        `json:"fixed_answer,omitempty" doc:"A fixed answer that needs no model, for example for unit cost questions. The question then sends nothing."`
}

// ToolInfo is one tool that the model can call (section 5.8.2).
type ToolInfo struct {
	Name  string `json:"name" doc:"For example \"get_breakdown\"."`
	Label string `json:"label" doc:"The tool in plain words, for example \"Cost totals for a period\"."`
	Sends string `json:"sends" doc:"What the tool sends to the AI provider, in plain words."`
}

// AskRequest is one question in a conversation.
type AskRequest struct {
	Question       string `json:"question" minLength:"1" maxLength:"500" doc:"The question of the user."`
	FindingKey     string `json:"finding_key,omitempty" doc:"The finding on the screen, when the user asks on a finding page."`
	AcceptProvider bool   `json:"accept_provider,omitempty" doc:"The user accepted to send data to the endpoint. It records consent for the endpoint (section 5.8.3)."`
}

// ConversationSummary is one conversation with no turns.
type ConversationSummary struct {
	ID            string        `json:"id"`
	CreatedAt     time.Time     `json:"created_at"`
	EndpointHost  string        `json:"endpoint_host"`
	Model         string        `json:"model"`
	Mode          AssistantMode `json:"mode"`
	EndedAt       *time.Time    `json:"ended_at,omitempty" doc:"When a change to the endpoint, the model, or the mode ended the conversation. A question to an ended conversation gives 409."`
	QuestionCount int           `json:"question_count" minimum:"0" doc:"The questions with an answer. A question with no answer does not count toward the limit."`
	QuestionLimit int           `json:"question_limit" doc:"The most questions in one conversation: 10."`
	RunningJobID  string        `json:"running_job_id,omitempty" doc:"The ai_answer job of the question that runs now. Only one question runs at a time."`
}

// ConversationList is the list of conversations, newest first.
type ConversationList struct {
	Conversations []ConversationSummary `json:"conversations"`
}

// Conversation is one conversation with its questions and answers, oldest first.
type Conversation struct {
	ConversationSummary
	Turns []AnswerResult `json:"turns"`
}

// AnswerStatus is the result of one question.
type AnswerStatus string

const (
	// AnswerAnswered: the answer passed answer validation.
	AnswerAnswered AnswerStatus = "answered"
	// AnswerInvalid: the model gave no valid JSON answer, also after one more request.
	AnswerInvalid AnswerStatus = "invalid"
	// AnswerFailed: the AI provider failed, for example with a timeout or a 401 answer.
	AnswerFailed AnswerStatus = "failed"
	// AnswerCancelled: the user stopped the question after requests went to the AI provider.
	AnswerCancelled AnswerStatus = "cancelled"
)

func (AnswerStatus) Values() []AnswerStatus {
	return []AnswerStatus{AnswerAnswered, AnswerInvalid, AnswerFailed, AnswerCancelled}
}

// AnswerResult is the result of one question: the result of its ai_answer
// job and one turn of its conversation. All texts have the real names, and
// stand-in names only where the answer used an unknown one.
type AnswerResult struct {
	LogID          string        `json:"log_id" doc:"The AI log row of the question. GET /ai/log/{id} shows the exact requests."`
	ConversationID string        `json:"conversation_id"`
	Turn           int           `json:"turn" minimum:"1"`
	At             time.Time     `json:"at"`
	Question       string        `json:"question" doc:"The question as the user wrote it."`
	SentQuestion   string        `json:"sent_question" doc:"The question as it went to the AI provider, with stand-in names."`
	Mode           AssistantMode `json:"mode"`
	QuestionType   QuestionType  `json:"question_type,omitempty" doc:"Guided mode: the type of the question."`
	Status         AnswerStatus  `json:"status"`
	Answer         *Answer       `json:"answer,omitempty" doc:"Only for the status answered."`
	LeftOut        int           `json:"left_out" minimum:"0" doc:"The statements that answer validation removed because they did not cite valid evidence. The panel says \"The tool removed N statements. They did not cite valid evidence.\""`
	Evidence       []Evidence    `json:"evidence" doc:"The evidence of the question, in ID order. It also shows when the answer is not valid."`
	Periods        []DataPeriod  `json:"periods" doc:"The periods of the data that the evidence covers. The panel shows them under the question, for example \"Data used: September 2026 compared with August 2026\". Empty when no tool read a period."`
	Error          string        `json:"error,omitempty" doc:"Why there is no answer. Only for the statuses invalid and failed."`
	Fix            string        `json:"fix,omitempty"`
}

// DataPeriod is one period of the data that the evidence of a question covers.
type DataPeriod struct {
	Period       domain.Period  `json:"period"`
	ComparedWith *domain.Period `json:"compared_with,omitempty" doc:"The earlier period of a comparison. Absent when the evidence has only the one period."`
}

// Answer has the four lists of section 5.8.6, after answer validation.
type Answer struct {
	Facts          []AnswerFact  `json:"facts" doc:"Statements from the data. Each one cites evidence."`
	PossibleCauses []AnswerCause `json:"possible_causes" doc:"Possible causes. Show them in italic text, each with its test."`
	Unknowns       []AnswerText  `json:"unknowns" doc:"Data that the answer needs but does not have."`
	NextSteps      []AnswerText  `json:"next_steps"`
}

// AnswerText is one text of an answer. Parts split the text, so that the UI
// can mark the numbers and stand-in names that are not in the evidence.
type AnswerText struct {
	Text  string     `json:"text" doc:"Plain text. Never render it as HTML or Markdown."`
	Parts []TextPart `json:"parts" doc:"The text in parts, in order. Joined, they give text."`
}

// Plain is the text with the note "(not in evidence)" after each marked part, for plain-text output.
func (t AnswerText) Plain() string {
	var b strings.Builder
	for _, p := range t.Parts {
		b.WriteString(p.Text)
		if p.NotInEvidence {
			b.WriteString(" (not in evidence)")
		}
	}
	return strings.TrimSpace(b.String())
}

// TextPart is a part of a text.
type TextPart struct {
	Text          string `json:"text"`
	NotInEvidence bool   `json:"not_in_evidence,omitempty" doc:"True for a number that answer validation cannot match to the evidence, or for an unknown stand-in name. Show it with a dotted underline and the note \"Not in evidence\"."`
}

// AnswerFact is a statement from the data.
type AnswerFact struct {
	AnswerText
	Evidence []string `json:"evidence" minItems:"1" doc:"The E-IDs and F-IDs that the fact cites, for example [\"E1\", \"F2\"]."`
}

// AnswerCause is a possible cause with its evidence and the data that would test it.
type AnswerCause struct {
	AnswerText
	Evidence []string   `json:"evidence" doc:"The E-IDs and F-IDs that support the cause."`
	Test     AnswerText `json:"test" doc:"The data that would test the cause. The panel shows it as \"Test it: ...\"."`
}

// Evidence is one evidence item of a question. An E-ID has a query
// reference, and an F-ID has a finding key.
type Evidence struct {
	ID         string           `json:"id" doc:"For example \"E3\" or \"F1\". It is unique in the conversation."`
	Label      string           `json:"label" doc:"What the value is, for example \"Object Storage, net cost, 2026-09-01 to 2026-09-30\"."`
	Value      string           `json:"value,omitempty" doc:"The value as the model saw it, for example \"196.00 USD\"."`
	QueryRef   *domain.QueryRef `json:"query_ref,omitempty" doc:"For an E-ID: the query that selects the records. It shows the records with the current data."`
	FindingKey string           `json:"finding_key,omitempty" doc:"For an F-ID: the finding."`
}

// LogSource is what made an AI log row.
type LogSource string

const (
	LogAsk    LogSource = "ask"
	LogReport LogSource = "report"
)

func (LogSource) Values() []LogSource { return []LogSource{LogAsk, LogReport} }

// LogSummary is one AI log row with no request and response bodies.
type LogSummary struct {
	ID             string       `json:"id"`
	ConversationID string       `json:"conversation_id,omitempty" doc:"Absent for a report paragraph."`
	Source         LogSource    `json:"source"`
	Turn           int          `json:"turn" minimum:"1"`
	At             time.Time    `json:"at"`
	Question       string       `json:"question" doc:"The original question. A report paragraph has a fixed question."`
	Status         AnswerStatus `json:"status"`
	PromptVersion  string       `json:"prompt_version" doc:"The version of the fixed system prompt."`
	DurationMS     int64        `json:"duration_ms" minimum:"0"`
	EndpointHost   string       `json:"endpoint_host" doc:"The host of the AI provider that the row sent its requests to."`
	Local          bool         `json:"local" doc:"True when that AI provider is on this computer."`
}

// LogList is the AI log, newest first.
type LogList struct {
	Entries   []LogSummary `json:"entries"`
	Count     int          `json:"count" minimum:"0" doc:"All rows of the AI log."`
	SizeBytes int64        `json:"size_bytes" minimum:"0" doc:"The size of the stored requests, responses, and answers."`
}

// LogEntry is one AI log row: exactly what went to the AI provider and what the AI provider returned.
type LogEntry struct {
	LogSummary
	Requests         []json.RawMessage `json:"requests" doc:"The exact request bodies, after redaction. The log never stores headers."`
	Responses        []json.RawMessage `json:"responses" doc:"The exact response bodies. A response that is not JSON is a JSON string."`
	Answer           *Answer           `json:"answer,omitempty" doc:"The validated answer, with the stand-in names as the model wrote them."`
	Evidence         []Evidence        `json:"evidence" doc:"The index of each E-ID and F-ID to its query reference or finding key."`
	ShownAnswer      *Answer           `json:"shown_answer,omitempty" doc:"The validated answer with the real names, as the Ask panel shows it."`
	ShownEvidence    []Evidence        `json:"shown_evidence" doc:"The evidence with the real names, as the Ask panel shows it."`
	ValidationResult *Validation       `json:"validation_result,omitempty"`
}

// Validation is the result of answer validation (section 5.8.6), with the facts of the question that the log row needs.
type Validation struct {
	SentQuestion     string       `json:"sent_question" doc:"The question as it went to the AI provider, with stand-in names."`
	QuestionType     QuestionType `json:"question_type,omitempty" doc:"Guided mode: the type of the question."`
	Retried          bool         `json:"retried" doc:"True when the first answer did not parse or did not obey the schema, so the tool asked one more time."`
	Errors           []string     `json:"errors" doc:"The parse and schema errors, one for each attempt that failed."`
	LeftOut          int          `json:"left_out" minimum:"0" doc:"The facts that did not cite valid evidence: no ID, or an ID that does not exist in the conversation."`
	UnmatchedNumbers []string     `json:"unmatched_numbers" doc:"The numbers that match no value in the evidence."`
	UnknownNames     []string     `json:"unknown_names" doc:"The stand-in names in the answer that the pseudonym map does not have."`
	Periods          []DataPeriod `json:"periods,omitempty" doc:"The periods of the data that the evidence covers."`
	Error            string       `json:"error,omitempty" doc:"Why the question has no answer. Only for the statuses invalid and failed."`
	ProviderError    string       `json:"provider_error,omitempty" doc:"The technical error of the AI provider, for example a network error. Only the AI log shows it."`
	Fix              string       `json:"fix,omitempty"`
}
