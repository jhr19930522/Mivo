package event

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"

	"github.com/Tencent/WeKnora/internal/anonymize"
)

const (
	defaultAnonStreamID   = "_default"
	anonPrefixFinalAnswer = "final_answer:"
	anonPrefixThought     = "thought:"
	anonPrefixReflection  = "reflection:"
	anonPrefixChatStream  = "chat_stream:"
)

// WrapWithAnonymizer installs an ADR-0009 Line 2 streaming anonymization filter
// on eb so every subscriber (SSE delivery, persistence, MCP ask, etc.) receives
// only filtered text, with zero held-back runes dropped at stream end.
//
// When eb is nil, returns nil. When sf is nil or backed by an empty Denylist,
// returns eb unchanged (zero overhead no-op).
func WrapWithAnonymizer(eb *EventBus, sf *anonymize.StreamFilter) *EventBus {
	if eb == nil || sf.IsEmpty() {
		return eb
	}
	interceptor := newAnonymizeInterceptor(sf)
	eb.SetEmitFilter(interceptor.filter)
	return eb
}

// NewAnonymizedEventBus creates a new EventBus wrapped with sf.
func NewAnonymizedEventBus(sf *anonymize.StreamFilter) *EventBus {
	return WrapWithAnonymizer(NewEventBus(), sf)
}

type anonStreamMeta struct {
	eventType  EventType
	origID     string
	sessionID  string
	requestID  string
	iteration  int
	isFallback bool
	toolCallID string
	query      string
	modelID    string
}

type anonymizeInterceptor struct {
	sf      *anonymize.StreamFilter
	mu      sync.Mutex
	streams map[string]anonStreamMeta
}

func newAnonymizeInterceptor(sf *anonymize.StreamFilter) *anonymizeInterceptor {
	return &anonymizeInterceptor{
		sf:      sf,
		streams: make(map[string]anonStreamMeta),
	}
}

func streamKey(prefix, eventID string) string {
	if eventID == "" {
		return prefix + defaultAnonStreamID
	}
	return prefix + eventID
}

func (a *anonymizeInterceptor) filter(evt Event) []Event {
	a.mu.Lock()
	defer a.mu.Unlock()

	switch evt.Type {
	case EventAgentFinalAnswer:
		return a.filterFinalAnswerLocked(evt)
	case EventAgentThought:
		return a.filterThoughtLocked(evt)
	case EventAgentReflection:
		return a.filterReflectionLocked(evt)
	case EventChatStream:
		return a.filterChatStreamLocked(evt)
	case EventChatComplete:
		return a.filterChatCompleteLocked(evt)
	case EventSessionTitle:
		return a.filterSessionTitleLocked(evt)
	case EventAgentProgress:
		return a.filterProgressLocked(evt)
	case EventAgentToolCall:
		return a.filterToolCallLocked(evt)
	case EventAgentToolResult:
		return a.filterToolResultLocked(evt)
	case EventAgentReferences:
		return a.filterReferencesLocked(evt)
	case EventAgentPromptRequired:
		return a.filterPromptRequiredLocked(evt)
	case EventAgentComplete:
		return a.filterCompleteLocked(evt)
	case EventError:
		return a.filterErrorLocked(evt)
	case EventStop:
		return a.filterStopLocked(evt)
	default:
		return []Event{evt}
	}
}

func (a *anonymizeInterceptor) filterFinalAnswerLocked(evt Event) []Event {
	data, ok := evt.Data.(AgentFinalAnswerData)
	if !ok {
		return []Event{evt}
	}

	key := streamKey(anonPrefixFinalAnswer, evt.ID)

	if data.Replace {
		a.sf.Reset(key)
		delete(a.streams, key)
		if data.Done {
			data.Content = a.sf.FilterComplete(data.Content)
		} else if data.Content != "" {
			a.streams[key] = anonStreamMeta{
				eventType:  EventAgentFinalAnswer,
				origID:     evt.ID,
				sessionID:  evt.SessionID,
				requestID:  evt.RequestID,
				isFallback: data.IsFallback,
			}
			data.Content = a.sf.Push(key, data.Content)
		}
		evt.Data = data
		return []Event{evt}
	}

	if data.Done {
		var out []Event
		// If caller omitted evt.ID on the Done event while earlier chunks used
		// explicit IDs, drain any other open final_answer streams first.
		if evt.ID == "" {
			out = append(out, a.flushPrefixExceptLocked(anonPrefixFinalAnswer, key, evt)...)
		}
		prefix := a.sf.Push(key, data.Content)
		tail := a.sf.Flush(key)
		delete(a.streams, key)
		data.Content = prefix + tail
		evt.Data = data
		return append(out, evt)
	}

	if data.Content == "" {
		return []Event{evt}
	}

	a.streams[key] = anonStreamMeta{
		eventType:  EventAgentFinalAnswer,
		origID:     evt.ID,
		sessionID:  evt.SessionID,
		requestID:  evt.RequestID,
		isFallback: data.IsFallback,
	}
	filtered := a.sf.Push(key, data.Content)
	if filtered == "" && !data.Truncated && data.Usage == nil {
		return nil
	}
	data.Content = filtered
	evt.Data = data
	return []Event{evt}
}

func (a *anonymizeInterceptor) filterThoughtLocked(evt Event) []Event {
	data, ok := evt.Data.(AgentThoughtData)
	if !ok {
		return []Event{evt}
	}

	key := streamKey(anonPrefixThought, evt.ID)
	if data.Done {
		var out []Event
		if evt.ID == "" {
			out = append(out, a.flushPrefixExceptLocked(anonPrefixThought, key, evt)...)
		}
		prefix := a.sf.Push(key, data.Content)
		tail := a.sf.Flush(key)
		delete(a.streams, key)
		data.Content = prefix + tail
		evt.Data = data
		return append(out, evt)
	}

	if data.Content == "" {
		return []Event{evt}
	}

	a.streams[key] = anonStreamMeta{
		eventType: EventAgentThought,
		origID:    evt.ID,
		sessionID: evt.SessionID,
		requestID: evt.RequestID,
		iteration: data.Iteration,
	}
	filtered := a.sf.Push(key, data.Content)
	if filtered == "" {
		return nil
	}
	data.Content = filtered
	evt.Data = data
	return []Event{evt}
}

func (a *anonymizeInterceptor) filterReflectionLocked(evt Event) []Event {
	data, ok := evt.Data.(AgentReflectionData)
	if !ok {
		return []Event{evt}
	}

	key := streamKey(anonPrefixReflection, evt.ID)
	if data.Done {
		var out []Event
		if evt.ID == "" {
			out = append(out, a.flushPrefixExceptLocked(anonPrefixReflection, key, evt)...)
		}
		prefix := a.sf.Push(key, data.Content)
		tail := a.sf.Flush(key)
		delete(a.streams, key)
		data.Content = prefix + tail
		evt.Data = data
		return append(out, evt)
	}

	if data.Content == "" {
		return []Event{evt}
	}

	a.streams[key] = anonStreamMeta{
		eventType:  EventAgentReflection,
		origID:     evt.ID,
		sessionID:  evt.SessionID,
		requestID:  evt.RequestID,
		iteration:  data.Iteration,
		toolCallID: data.ToolCallID,
	}
	filtered := a.sf.Push(key, data.Content)
	if filtered == "" {
		return nil
	}
	data.Content = filtered
	evt.Data = data
	return []Event{evt}
}

func (a *anonymizeInterceptor) filterChatStreamLocked(evt Event) []Event {
	data, ok := evt.Data.(ChatData)
	if !ok {
		return []Event{evt}
	}

	if data.Response != "" {
		data.Response = a.sf.FilterComplete(data.Response)
	}
	if data.StreamChunk == "" {
		evt.Data = data
		return []Event{evt}
	}

	key := streamKey(anonPrefixChatStream, evt.ID)
	a.streams[key] = anonStreamMeta{
		eventType: EventChatStream,
		origID:    evt.ID,
		sessionID: evt.SessionID,
		requestID: evt.RequestID,
		query:     data.Query,
		modelID:   data.ModelID,
	}
	filtered := a.sf.Push(key, data.StreamChunk)
	if filtered == "" && data.Response == "" {
		return nil
	}
	data.StreamChunk = filtered
	evt.Data = data
	return []Event{evt}
}

func (a *anonymizeInterceptor) filterChatCompleteLocked(evt Event) []Event {
	data, ok := evt.Data.(ChatData)
	if !ok {
		return []Event{evt}
	}

	flushed := a.flushPrefixExceptLocked(anonPrefixChatStream, "", evt)
	data.Response = a.sf.FilterComplete(data.Response)
	data.StreamChunk = a.sf.FilterComplete(data.StreamChunk)
	evt.Data = data
	return append(flushed, evt)
}

func (a *anonymizeInterceptor) filterSessionTitleLocked(evt Event) []Event {
	data, ok := evt.Data.(SessionTitleData)
	if !ok {
		return []Event{evt}
	}
	data.Title = a.sf.FilterComplete(data.Title)
	evt.Data = data
	return []Event{evt}
}

func (a *anonymizeInterceptor) filterProgressLocked(evt Event) []Event {
	data, ok := evt.Data.(AgentProgressData)
	if !ok {
		return []Event{evt}
	}
	// AgentProgress reusing an answer's event ID retracts previously streamed
	// text for that ID (see AgentStreamHandler.handleProgress). Discard any
	// held-back fragment so it cannot leak later.
	if evt.ID != "" {
		ansKey := streamKey(anonPrefixFinalAnswer, evt.ID)
		a.sf.Reset(ansKey)
		delete(a.streams, ansKey)
	}
	data.Content = a.sf.FilterComplete(data.Content)
	evt.Data = data
	return []Event{evt}
}

func (a *anonymizeInterceptor) filterToolCallLocked(evt Event) []Event {
	// Flush any open thought or preamble answer buffers before the tool call
	// arrives so thoughts finish in order and preambles are cleanly superseded
	// instead of flushing later at EventAgentComplete.
	var out []Event
	out = append(out, a.flushPrefixExceptLocked(anonPrefixThought, "", evt)...)
	out = append(out, a.flushPrefixExceptLocked(anonPrefixFinalAnswer, "", evt)...)

	if data, ok := evt.Data.(AgentToolCallData); ok {
		if data.Hint != "" {
			data.Hint = a.sf.FilterComplete(data.Hint)
			evt.Data = data
		}
	}
	return append(out, evt)
}

func (a *anonymizeInterceptor) filterToolResultLocked(evt Event) []Event {
	data, ok := evt.Data.(AgentToolResultData)
	if !ok {
		return []Event{evt}
	}
	dl := a.sf.Denylist()
	data.Output = a.sf.FilterComplete(data.Output)
	data.Error = a.sf.FilterComplete(data.Error)
	if len(data.Data) > 0 {
		data.Data = anonymize.ScrubMap(dl, data.Data)
	}
	evt.Data = data
	return []Event{evt}
}

func (a *anonymizeInterceptor) filterReferencesLocked(evt Event) []Event {
	data, ok := evt.Data.(AgentReferencesData)
	if !ok {
		return []Event{evt}
	}
	if data.References != nil {
		data.References = anonymize.ScrubValue(a.sf.Denylist(), data.References)
	}
	evt.Data = data
	return []Event{evt}
}

func (a *anonymizeInterceptor) filterPromptRequiredLocked(evt Event) []Event {
	data, ok := evt.Data.(AgentPromptRequiredData)
	if !ok {
		return []Event{evt}
	}
	if len(data.Request) > 0 {
		if scrubbed, ok := anonymize.ScrubValue(a.sf.Denylist(), data.Request).(json.RawMessage); ok {
			data.Request = scrubbed
		}
	}
	evt.Data = data
	return []Event{evt}
}

func (a *anonymizeInterceptor) filterCompleteLocked(evt Event) []Event {
	flushed := a.flushAllLocked(evt)
	if data, ok := evt.Data.(AgentCompleteData); ok {
		dl := a.sf.Denylist()
		data.FinalAnswer = a.sf.FilterComplete(data.FinalAnswer)
		if data.AgentSteps != nil {
			data.AgentSteps = anonymize.ScrubValue(dl, data.AgentSteps)
		}
		if len(data.KnowledgeRefs) > 0 {
			if scrubbed, ok := anonymize.ScrubValue(dl, data.KnowledgeRefs).([]interface{}); ok {
				data.KnowledgeRefs = scrubbed
			}
		}
		evt.Data = data
	}
	return append(flushed, evt)
}

func (a *anonymizeInterceptor) filterErrorLocked(evt Event) []Event {
	flushed := a.flushAllLocked(evt)
	if data, ok := evt.Data.(ErrorData); ok {
		data.Error = a.sf.FilterComplete(data.Error)
		evt.Data = data
	}
	return append(flushed, evt)
}

func (a *anonymizeInterceptor) filterStopLocked(evt Event) []Event {
	flushed := a.flushAllLocked(evt)
	return append(flushed, evt)
}

func (a *anonymizeInterceptor) flushPrefixExceptLocked(prefix, skipKey string, fallback Event) []Event {
	var keys []string
	for k := range a.streams {
		if strings.HasPrefix(k, prefix) && k != skipKey {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)

	var out []Event
	for _, k := range keys {
		meta := a.streams[k]
		delete(a.streams, k)
		if text := a.sf.Flush(k); text != "" {
			if ev, ok := buildFlushedEvent(meta, text, fallback); ok {
				out = append(out, ev)
			}
		}
	}
	return out
}

func (a *anonymizeInterceptor) flushAllLocked(fallback Event) []Event {
	flushedMap := a.sf.FlushAll()
	if len(flushedMap) == 0 {
		clear(a.streams)
		return nil
	}

	keys := make([]string, 0, len(flushedMap))
	for k := range flushedMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]Event, 0, len(keys))
	for _, k := range keys {
		text := flushedMap[k]
		meta, hasMeta := a.streams[k]
		delete(a.streams, k)
		if text == "" {
			continue
		}
		if !hasMeta {
			meta = inferMetaFromKey(k, fallback)
		}
		if ev, ok := buildFlushedEvent(meta, text, fallback); ok {
			out = append(out, ev)
		}
	}
	clear(a.streams)
	return out
}

func inferMetaFromKey(key string, fallback Event) anonStreamMeta {
	meta := anonStreamMeta{
		sessionID: fallback.SessionID,
		requestID: fallback.RequestID,
	}
	switch {
	case strings.HasPrefix(key, anonPrefixFinalAnswer):
		meta.eventType = EventAgentFinalAnswer
		meta.origID = strings.TrimPrefix(key, anonPrefixFinalAnswer)
	case strings.HasPrefix(key, anonPrefixThought):
		meta.eventType = EventAgentThought
		meta.origID = strings.TrimPrefix(key, anonPrefixThought)
	case strings.HasPrefix(key, anonPrefixReflection):
		meta.eventType = EventAgentReflection
		meta.origID = strings.TrimPrefix(key, anonPrefixReflection)
	case strings.HasPrefix(key, anonPrefixChatStream):
		meta.eventType = EventChatStream
		meta.origID = strings.TrimPrefix(key, anonPrefixChatStream)
	}
	if meta.origID == defaultAnonStreamID {
		meta.origID = ""
	}
	return meta
}

func buildFlushedEvent(meta anonStreamMeta, text string, fallback Event) (Event, bool) {
	sessionID := meta.sessionID
	if sessionID == "" {
		sessionID = fallback.SessionID
	}
	requestID := meta.requestID
	if requestID == "" {
		requestID = fallback.RequestID
	}

	switch meta.eventType {
	case EventAgentFinalAnswer:
		return Event{
			ID:        meta.origID,
			Type:      EventAgentFinalAnswer,
			SessionID: sessionID,
			RequestID: requestID,
			Data: AgentFinalAnswerData{
				Content:    text,
				Done:       false,
				IsFallback: meta.isFallback,
			},
		}, true
	case EventAgentThought:
		return Event{
			ID:        meta.origID,
			Type:      EventAgentThought,
			SessionID: sessionID,
			RequestID: requestID,
			Data: AgentThoughtData{
				Content:   text,
				Iteration: meta.iteration,
				Done:      false,
			},
		}, true
	case EventAgentReflection:
		return Event{
			ID:        meta.origID,
			Type:      EventAgentReflection,
			SessionID: sessionID,
			RequestID: requestID,
			Data: AgentReflectionData{
				ToolCallID: meta.toolCallID,
				Content:    text,
				Iteration:  meta.iteration,
				Done:       false,
			},
		}, true
	case EventChatStream:
		return Event{
			ID:        meta.origID,
			Type:      EventChatStream,
			SessionID: sessionID,
			RequestID: requestID,
			Data: ChatData{
				Query:       meta.query,
				ModelID:     meta.modelID,
				StreamChunk: text,
				IsStream:    true,
			},
		}, true
	default:
		return Event{}, false
	}
}
