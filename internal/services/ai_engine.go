package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/shared"

	"openwrt-controller/internal/database"
)

type aiCompletion struct {
	Model   string `json:"model"`
	Choices []struct {
		Message      aiChatMessage `json:"message"`
		FinishReason string        `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
		// CachedTokens is populated from prompt_tokens_details when
		// the backend exposes it (llama.cpp slot cache accounting).
		CachedTokens int `json:"-"`
	} `json:"usage"`
}

func aiEnginePassphrase() string { return os.Getenv("AI_ENGINE_ENCRYPTION_KEY") }

func SealAIKey(key string) (string, error) {
	passphrase := aiEnginePassphrase()
	if passphrase == "" {
		return "", fmt.Errorf("AI_ENGINE_ENCRYPTION_KEY is not set")
	}
	env, err := SealWithPassphrase(key, passphrase)
	if err != nil {
		return "", err
	}
	return EncodeEnvelope(env), nil
}

func openAIKey(raw string) string {
	if raw == "" {
		return ""
	}
	if passphrase := aiEnginePassphrase(); passphrase != "" {
		if env, err := DecodeEnvelope(raw); err == nil {
			if key, err := OpenWithPassphrase(env, passphrase); err == nil {
				return key
			}
		}
	}
	return raw
}

func ParseAICompletion(content string) (string, error) {
	var intent ChatOpsIntent
	content = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(content, "```json"), "```"))
	if err := json.Unmarshal([]byte(content), &intent); err != nil {
		return "", err
	}
	return content, nil
}

func completeAI(systemPrompt, userPrompt string, jsonMode bool) (string, string, int, error) {
	return completeAIContext(context.Background(), systemPrompt, userPrompt, jsonMode)
}

// completeAIContext preserves the platform-wide legacy AI engine contract for
// non-Sentinel callers. Sentinel investigations use completeSentinelReasoningContext
// so routing policy remains outside domain logic.
func completeAIContext(ctx context.Context, systemPrompt, userPrompt string, jsonMode bool) (string, string, int, error) {
	settings := database.GetPlatformSettings()
	baseURL := strings.TrimRight(settings.AIEngineBaseURL, "/")
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	model := strings.TrimSpace(settings.AIEngineModel)
	if model == "" {
		model = "gpt-4o-mini"
	}
	apiKey := openAIKey(settings.AIEngineAPIKey)
	if apiKey == "" && !sentinelURLIsLocal(baseURL) {
		return "", "", 0, fmt.Errorf("AI engine API key is not configured")
	}
	return completeAIEndpointContext(ctx, baseURL, model, apiKey, systemPrompt, userPrompt, jsonMode, nil)
}

// completeAIEndpointContext is the provider-agnostic OpenAI-compatible
// transport primitive. It knows an endpoint/model/key, but no Sentinel
// reasoning classes or provider names.
func dialSentinelPrivateEndpoint(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	for _, candidate := range addresses {
		if !sentinelPrivateIP(candidate.IP) {
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(candidate.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, fmt.Errorf("no reachable private address for off-grid AI endpoint")
}

var offgridAIClient = &http.Client{
	Timeout:   300 * time.Second,
	Transport: &http.Transport{ForceAttemptHTTP2: true, DialContext: dialSentinelPrivateEndpoint},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func completeAIEndpointContext(ctx context.Context, baseURL, model, apiKey, systemPrompt, userPrompt string, jsonMode bool, thinking *bool) (string, string, int, error) {
	return completeAIEndpointContextWithCache(ctx, baseURL, model, apiKey, systemPrompt, userPrompt, jsonMode, thinking, true)
}

// completeAIEndpointContextWithCache is completeAIEndpointContext with
// explicit llama.cpp prompt-cache participation. One-shot jobs
// (curation, frontier escalation, isolated verifications) pass
// cachePrompt=false so they do not evict long-lived prefixes.
func completeAIEndpointContextWithCache(ctx context.Context, baseURL, model, apiKey, systemPrompt, userPrompt string, jsonMode bool, thinking *bool, cachePrompt bool) (string, string, int, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	model = strings.TrimSpace(model)
	if baseURL == "" || model == "" {
		return "", "", 0, fmt.Errorf("AI endpoint and model are required")
	}
	payload := map[string]interface{}{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
		"cache_prompt": cachePrompt,
	}
	if jsonMode {
		payload["response_format"] = map[string]string{"type": "json_object"}
	}
	if thinking != nil {
		payload["enable_thinking"] = *thinking
		payload["caching"] = false
	}
	result, err := requestAICompletion(ctx, baseURL, apiKey, payload)
	if err != nil {
		return "", result.Model, result.Usage.TotalTokens, err
	}
	return result.Choices[0].Message.Content, result.Model, result.Usage.TotalTokens, nil
}

func toOpenAIChatMessages(raw any) ([]openai.ChatCompletionMessageParamUnion, error) {
	var msgs []aiChatMessage
	switch v := raw.(type) {
	case []aiChatMessage:
		msgs = v
	default:
		encoded, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("encode messages: %w", err)
		}
		if err := json.Unmarshal(encoded, &msgs); err != nil {
			return nil, fmt.Errorf("decode messages: %w", err)
		}
	}
	out := make([]openai.ChatCompletionMessageParamUnion, 0, len(msgs))
	for _, m := range msgs {
		switch m.Role {
		case "system":
			out = append(out, openai.SystemMessage(m.Content))
		case "tool":
			out = append(out, openai.ToolMessage(m.Content, m.ToolCallID))
		case "assistant":
			assistant := &openai.ChatCompletionAssistantMessageParam{}
			if m.Content != "" || len(m.ToolCalls) == 0 {
				assistant.Content.OfString = openai.String(m.Content)
			}
			for _, tc := range m.ToolCalls {
				assistant.ToolCalls = append(assistant.ToolCalls, openai.ChatCompletionMessageToolCallUnionParam{
					OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
						ID: tc.ID,
						Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
							Name:      tc.Function.Name,
							Arguments: tc.Function.Arguments,
						},
					},
				})
			}
			if m.ReasoningContent != "" {
				// preserve_thinking: re-send the assistant turn's
				// reasoning exactly as received. Dropping or editing
				// it changes the rendered prefix from this turn on
				// and forfeits the llama.cpp prefill cache hit.
				assistant.SetExtraFields(map[string]any{"reasoning_content": m.ReasoningContent})
			}
			out = append(out, openai.ChatCompletionMessageParamUnion{OfAssistant: assistant})
		default:
			out = append(out, openai.UserMessage(m.Content))
		}
	}
	return out, nil
}

func toOpenAIChatTools(raw any) []openai.ChatCompletionToolUnionParam {
	list, ok := raw.([]map[string]any)
	if !ok || len(list) == 0 {
		return nil
	}
	tools := make([]openai.ChatCompletionToolUnionParam, 0, len(list))
	for _, entry := range list {
		fn, ok := entry["function"].(map[string]any)
		if !ok {
			continue
		}
		name, _ := fn["name"].(string)
		desc, _ := fn["description"].(string)
		params, _ := fn["parameters"].(map[string]any)
		def := shared.FunctionDefinitionParam{
			Name: name,
		}
		if desc != "" {
			def.Description = openai.String(desc)
		}
		if params != nil {
			def.Parameters = shared.FunctionParameters(params)
		}
		tools = append(tools, openai.ChatCompletionFunctionTool(def))
	}
	return tools
}

func sentinelJSONContentTypeMiddleware(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	resp, err := next(req)
	if err != nil || resp == nil {
		return resp, err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
		if ct == "" || strings.HasPrefix(ct, "text/plain") {
			resp.Header.Set("Content-Type", "application/json")
		}
	}
	return resp, nil
}

func prepareAICompletionRequest(baseURL, apiKey string, payload map[string]interface{}) (openai.ChatCompletionNewParams, []option.RequestOption, error) {
	httpClient := &http.Client{Timeout: 300 * time.Second}
	if sentinelBoolEnv(os.Getenv, "SENTINEL_OFFGRID", false) {
		if !sentinelOffgridEndpoint(baseURL) {
			return openai.ChatCompletionNewParams{}, nil, fmt.Errorf("off-grid AI requires an HTTP(S) local endpoint")
		}
		httpClient = offgridAIClient
	}

	model, _ := payload["model"].(string)
	messages, err := toOpenAIChatMessages(payload["messages"])
	if err != nil {
		return openai.ChatCompletionNewParams{}, nil, err
	}

	params := openai.ChatCompletionNewParams{
		Model:    shared.ChatModel(model),
		Messages: messages,
	}
	if tools := toOpenAIChatTools(payload["tools"]); len(tools) > 0 {
		params.Tools = tools
	}
	if tc, ok := payload["tool_choice"].(string); ok && tc != "" {
		params.ToolChoice = openai.ChatCompletionToolChoiceOptionUnionParam{
			OfAuto: param.NewOpt(tc),
		}
	}
	if rf, ok := payload["response_format"].(map[string]string); ok && rf["type"] == "json_object" {
		obj := shared.NewResponseFormatJSONObjectParam()
		params.ResponseFormat = openai.ChatCompletionNewParamsResponseFormatUnion{
			OfJSONObject: &obj,
		}
	}

	normalizedBaseURL := strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/"
	opts := []option.RequestOption{
		option.WithBaseURL(normalizedBaseURL),
		option.WithHTTPClient(httpClient),
		option.WithMaxRetries(1),
		option.WithMiddleware(sentinelJSONContentTypeMiddleware),
	}
	if apiKey != "" {
		opts = append(opts, option.WithAPIKey(apiKey))
	} else {
		// Prevent OPENAI_API_KEY from leaking to keyless local inference endpoints.
		opts = append(opts, option.WithAPIKey(""), option.WithHeaderDel("Authorization"))
	}
	if thinking, explicit := payload["enable_thinking"]; explicit {
		opts = append(opts,
			option.WithHeader("Cache-Control", "no-cache, no-store"),
			option.WithJSONSet("enable_thinking", thinking),
		)
	}
	if caching, explicit := payload["caching"]; explicit {
		opts = append(opts, option.WithJSONSet("caching", caching))
	}
	if cachePrompt, explicit := payload["cache_prompt"].(bool); explicit {
		// llama.cpp prompt-cache hygiene: one-shot jobs pass false so
		// they do not evict long-lived investigation prefixes from
		// --cache-ram; investigation loops pass true.
		opts = append(opts, option.WithJSONSet("cache_prompt", cachePrompt))
	}
	return params, opts, nil
}

func requestAICompletion(ctx context.Context, baseURL, apiKey string, payload map[string]interface{}) (aiCompletion, error) {
	params, opts, err := prepareAICompletionRequest(baseURL, apiKey, payload)
	if err != nil {
		return aiCompletion{}, err
	}
	client := openai.NewClient(opts...)
	resp, err := client.Chat.Completions.New(ctx, params)
	if err != nil {
		return aiCompletion{}, fmt.Errorf("AI engine request failed: %w", err)
	}
	if len(resp.Choices) == 0 {
		return aiCompletion{Model: resp.Model}, fmt.Errorf("AI engine returned no choices")
	}

	result := aiCompletion{Model: resp.Model}
	result.Usage.PromptTokens = int(resp.Usage.PromptTokens)
	result.Usage.CompletionTokens = int(resp.Usage.CompletionTokens)
	result.Usage.TotalTokens = int(resp.Usage.TotalTokens)
	result.Usage.CachedTokens = int(resp.Usage.PromptTokensDetails.CachedTokens)

	for _, choice := range resp.Choices {
		msg := aiChatMessage{
			Role:    string(choice.Message.Role),
			Content: choice.Message.Content,
		}
		for _, key := range []string{"reasoning_content", "reasoning"} {
			if rawField, ok := choice.Message.JSON.ExtraFields[key]; ok && rawField.Raw() != "" {
				var reasoning string
				if json.Unmarshal([]byte(rawField.Raw()), &reasoning) == nil && reasoning != "" {
					msg.ReasoningContent = reasoning
					break
				}
			}
		}
		for _, tc := range choice.Message.ToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, aiToolCall{
				ID:   tc.ID,
				Type: tc.Type,
				Function: aiToolFunction{
					Name:      tc.Function.Name,
					Arguments: tc.Function.Arguments,
				},
			})
		}
		result.Choices = append(result.Choices, struct {
			Message      aiChatMessage `json:"message"`
			FinishReason string        `json:"finish_reason"`
		}{
			Message:      msg,
			FinishReason: choice.FinishReason,
		})
	}
	return result, nil
}

func requestAICompletionStreaming(ctx context.Context, baseURL, apiKey string, payload map[string]interface{}, onDelta func(string)) (aiCompletion, error) {
	params, opts, err := prepareAICompletionRequest(baseURL, apiKey, payload)
	if err != nil {
		return aiCompletion{}, err
	}
	opts = append(opts, option.WithJSONSet("stream_options", map[string]any{"include_usage": true}))
	client := openai.NewClient(opts...)
	stream := client.Chat.Completions.NewStreaming(ctx, params)
	defer stream.Close()

	var content strings.Builder
	var reasoning strings.Builder
	finishReason := ""
	model := ""
	var usage struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		TotalTokens         int `json:"total_tokens"`
		PromptTokensDetails struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	}
	toolByIndex := map[int64]*aiToolCall{}
	toolOrder := []int64{}
	sawChunk := false

	for stream.Next() {
		sawChunk = true
		chunk := stream.Current()
		model = chunk.Model
		if chunk.Usage.TotalTokens > 0 || chunk.Usage.PromptTokens > 0 {
			usage.PromptTokens = int(chunk.Usage.PromptTokens)
			usage.CompletionTokens = int(chunk.Usage.CompletionTokens)
			usage.TotalTokens = int(chunk.Usage.TotalTokens)
			usage.PromptTokensDetails.CachedTokens = int(chunk.Usage.PromptTokensDetails.CachedTokens)
		}
		for _, choice := range chunk.Choices {
			if choice.FinishReason != "" {
				finishReason = choice.FinishReason
			}
			delta := choice.Delta
			if delta.Content != "" {
				content.WriteString(delta.Content)
				if onDelta != nil {
					onDelta(delta.Content)
				}
			}
			for _, key := range []string{"reasoning_content", "reasoning"} {
				if rawField, ok := delta.JSON.ExtraFields[key]; ok && rawField.Raw() != "" {
					var r string
					if json.Unmarshal([]byte(rawField.Raw()), &r) == nil {
						reasoning.WriteString(r)
					}
				}
			}
			for _, tc := range delta.ToolCalls {
				entry, exists := toolByIndex[tc.Index]
				if !exists {
					entry = &aiToolCall{Type: "function"}
					toolByIndex[tc.Index] = entry
					toolOrder = append(toolOrder, tc.Index)
				}
				if tc.ID != "" {
					entry.ID = tc.ID
				}
				if tc.Type != "" {
					entry.Type = tc.Type
				}
				if tc.Function.Name != "" {
					entry.Function.Name = tc.Function.Name
				}
				entry.Function.Arguments += tc.Function.Arguments
			}
		}
	}
	if err := stream.Err(); err != nil {
		return aiCompletion{Model: model}, fmt.Errorf("AI engine streaming failed: %w", err)
	}
	if !sawChunk {
		return aiCompletion{Model: model}, fmt.Errorf("AI engine streaming returned no chunks")
	}
	msg := aiChatMessage{Role: "assistant", Content: content.String(), ReasoningContent: reasoning.String()}
	for _, idx := range toolOrder {
		msg.ToolCalls = append(msg.ToolCalls, *toolByIndex[idx])
	}
	result := aiCompletion{Model: model}
	result.Usage.PromptTokens = usage.PromptTokens
	result.Usage.CompletionTokens = usage.CompletionTokens
	result.Usage.TotalTokens = usage.TotalTokens
	result.Usage.CachedTokens = usage.PromptTokensDetails.CachedTokens
	result.Choices = append(result.Choices, struct {
		Message      aiChatMessage `json:"message"`
		FinishReason string        `json:"finish_reason"`
	}{Message: msg, FinishReason: finishReason})
	return result, nil
}

func AnalyzeFleetContext(contextLogs string) (string, string, []string, string, int, error) {
	return AnalyzeFleetContextForSchema("", contextLogs)
}

const sentinelTrustedIdentityGuidance = `IDENTITY AND TRUST POLICY:
The log stream may include identity annotations such as label, MAC, IP, uplink, and TRUSTED.
Use the human-readable label as the primary identifier and keep the MAC only as a secondary reference.
TRUSTED means an administrator declared that endpoint an expected operator/client origin for this site; it is context, not authentication and not a blanket allow-list.
Do not call lateral movement critical solely because a TRUSTED endpoint performs expected SSH/root administration on a managed node.
Still report failed authentication, credential abuse, persistence, unexpected destinations, privilege escalation, or activity outside the trust scope.
If an identity is unresolved, say so instead of inventing a hostname.`

func sentinelGlobalAnalysisPrompt(base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = defaultSentinelPrompt
	}
	return base + "\n\n" + sentinelTrustedIdentityGuidance
}

func AnalyzeFleetContextForSchema(schema, contextLogs string) (string, string, []string, string, int, error) {
	settings := database.GetPlatformSettings()
	prompt := sentinelGlobalAnalysisPrompt(settings.SentinelPrompt)
	identityDirectory := map[string]database.NetworkIdentity{}
	if strings.TrimSpace(schema) != "" {
		if loaded, err := database.LoadNetworkIdentityDirectory(schema, ""); err == nil {
			identityDirectory = loaded
			contextLogs = database.AnnotateNetworkText(contextLogs, identityDirectory)
		}
	}
	content, model, tokens, err := completeAI(prompt, "LOG STREAM:\n"+contextLogs, false)
	if err != nil {
		return "", "Low", []string{}, model, tokens, err
	}
	diagnosis, severity, devices, parsedModel, parsedTokens, parseErr := parseSentinelResult(content, model, tokens)
	if len(identityDirectory) > 0 {
		diagnosis = database.AnnotateNetworkText(diagnosis, identityDirectory)
		for i, device := range devices {
			if identity, ok := database.ResolveNetworkIdentity(identityDirectory, device); ok {
				devices[i] = fmt.Sprintf("%s (%s)", identity.DisplayLabel(), identity.MAC)
			} else {
				devices[i] = database.AnnotateNetworkText(device, identityDirectory)
			}
		}
	}
	return diagnosis, severity, devices, parsedModel, parsedTokens, parseErr
}

func parseSentinelResult(content, model string, tokens int) (string, string, []string, string, int, error) {
	severity := "Low"
	devices := []string{}
	for _, line := range strings.Split(content, "\n") {
		upper := strings.ToUpper(strings.TrimSpace(line))
		if idx := strings.Index(upper, "SEVERITY:"); idx >= 0 {
			severity = strings.Trim(strings.TrimSpace(line[idx+len("SEVERITY:"):]), "[]*`_")
		}
		if idx := strings.Index(upper, "DEVICES:"); idx >= 0 {
			for _, device := range strings.Split(strings.Trim(strings.TrimSpace(line[idx+len("DEVICES:"):]), "[]*`"), ",") {
				if device = strings.TrimSpace(device); device != "" {
					devices = append(devices, device)
				}
			}
		}
	}
	return strings.TrimSpace(content), severity, devices, model, tokens, nil
}

const defaultSentinelPrompt = `You are a Fleet Security Analyst. Analyze this cross-device log stream. Look for coordinated attacks, lateral movements, or cascading hardware failures. If Device A shows a login failure and Device B shows a login success from the same IP, flag it as CRITICAL SUSPICION. Be technical, concise, and provide a Recommended Action.

End your report with these exact lines:
SEVERITY: [Critical, High, Medium, Low]
DEVICES: [Device_Name_1, Device_Name_2]`
