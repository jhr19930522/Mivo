package event

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/anonymize"
)

func TestWrapWithAnonymizerNilAndEmptyNoOp(t *testing.T) {
	if got := WrapWithAnonymizer(nil, nil); got != nil {
		t.Fatalf("expected nil for nil bus")
	}
	bus := NewEventBus()
	if got := WrapWithAnonymizer(bus, nil); got != bus {
		t.Fatalf("expected same bus for nil stream filter")
	}
	if got := WrapWithAnonymizer(bus, anonymize.NewStreamFilter(anonymize.NewDenylist(nil))); got != bus {
		t.Fatalf("expected same bus for empty denylist")
	}

	var received string
	bus.On(EventAgentFinalAnswer, func(_ context.Context, evt Event) error {
		received += evt.Data.(AgentFinalAnswerData).Content
		return nil
	})
	if err := bus.Emit(context.Background(), Event{
		ID:   "ans-1",
		Type: EventAgentFinalAnswer,
		Data: AgentFinalAnswerData{Content: "示例银行", Done: true},
	}); err != nil {
		t.Fatalf("Emit error: %v", err)
	}
	if received != "示例银行" {
		t.Fatalf("no-op bus got %q, want 示例银行", received)
	}
}

func TestAnonymizedEventBusStreamsAndMultiSubscriberPersistence(t *testing.T) {
	dl := anonymize.NewDenylist([]string{"示例商业银行", "示例银行", "ABC Bank"})
	bus := NewAnonymizedEventBus(anonymize.NewStreamFilter(dl))

	// Register TWO subscribers (simulating SSE stream handler + DB persistence
	// listener in Quick Answer mode) and confirm BOTH get identical filtered output.
	var sseAnswer, persistedAnswer strings.Builder
	var sseThought, persistedThought strings.Builder
	var gotTitle string
	var gotComplete AgentCompleteData
	doneSeen := 0

	bus.On(EventAgentFinalAnswer, func(_ context.Context, evt Event) error {
		d := evt.Data.(AgentFinalAnswerData)
		sseAnswer.WriteString(d.Content)
		if d.Done {
			doneSeen++
		}
		return nil
	})
	bus.On(EventAgentFinalAnswer, func(ctx context.Context, evt Event) error {
		d := evt.Data.(AgentFinalAnswerData)
		persistedAnswer.WriteString(d.Content)
		// Re-entrant emit on Done (mirrors qa.go registerQuickAnswerCompletionHandler).
		if d.Done {
			return bus.Emit(ctx, Event{
				Type: EventAgentComplete,
				Data: AgentCompleteData{
					FinalAnswer: "总结：示例商业银行口径",
				},
			})
		}
		return nil
	})
	bus.On(EventAgentThought, func(_ context.Context, evt Event) error {
		sseThought.WriteString(evt.Data.(AgentThoughtData).Content)
		return nil
	})
	bus.On(EventAgentThought, func(_ context.Context, evt Event) error {
		persistedThought.WriteString(evt.Data.(AgentThoughtData).Content)
		return nil
	})
	bus.On(EventSessionTitle, func(_ context.Context, evt Event) error {
		gotTitle = evt.Data.(SessionTitleData).Title
		return nil
	})
	bus.On(EventAgentComplete, func(_ context.Context, evt Event) error {
		gotComplete = evt.Data.(AgentCompleteData)
		return nil
	})

	ctx := context.Background()

	// Stream thought split across chunk boundary.
	for _, chunk := range []string{"正在查询示", "例商业", "银行与ＡＢＣ ", "Ｂａｎｋ规则"} {
		if err := bus.Emit(ctx, Event{
			ID:   "thought-1",
			Type: EventAgentThought,
			Data: AgentThoughtData{Content: chunk, Done: false},
		}); err != nil {
			t.Fatalf("Emit thought error: %v", err)
		}
	}
	if err := bus.Emit(ctx, Event{
		ID:   "thought-1",
		Type: EventAgentThought,
		Data: AgentThoughtData{Done: true},
	}); err != nil {
		t.Fatalf("Emit thought done error: %v", err)
	}

	// Stream final answer split across chunk boundaries (including trailing safe chars).
	for _, chunk := range []string{"根据示", "例银", "行及示　例商业", "银行口径，结果正确！"} {
		if err := bus.Emit(ctx, Event{
			ID:   "ans-1",
			Type: EventAgentFinalAnswer,
			Data: AgentFinalAnswerData{Content: chunk, Done: false},
		}); err != nil {
			t.Fatalf("Emit answer error: %v", err)
		}
	}
	if err := bus.Emit(ctx, Event{
		ID:   "ans-1",
		Type: EventAgentFinalAnswer,
		Data: AgentFinalAnswerData{Done: true},
	}); err != nil {
		t.Fatalf("Emit answer done error: %v", err)
	}

	// Emit session title containing bank name.
	if err := bus.Emit(ctx, Event{
		Type: EventSessionTitle,
		Data: SessionTitleData{SessionID: "s1", Title: "示例商业银行贷款余额查询"},
	}); err != nil {
		t.Fatalf("Emit title error: %v", err)
	}

	wantThought := "正在查询某银行与某银行规则"
	if sseThought.String() != wantThought || persistedThought.String() != wantThought {
		t.Fatalf("thought mismatch: sse=%q persisted=%q want=%q", sseThought.String(), persistedThought.String(), wantThought)
	}
	wantAnswer := "根据某银行及某银行口径，结果正确！"
	if sseAnswer.String() != wantAnswer || persistedAnswer.String() != wantAnswer {
		t.Fatalf("answer mismatch: sse=%q persisted=%q want=%q", sseAnswer.String(), persistedAnswer.String(), wantAnswer)
	}
	if doneSeen != 1 {
		t.Fatalf("doneSeen = %d, want 1", doneSeen)
	}
	if gotTitle != "某银行贷款余额查询" {
		t.Fatalf("title = %q, want 某银行贷款余额查询", gotTitle)
	}
	if gotComplete.FinalAnswer != "总结：某银行口径" {
		t.Fatalf("complete.FinalAnswer = %q, want 总结：某银行口径", gotComplete.FinalAnswer)
	}
}

func TestAnonymizedEventBusReplaceResetAndToolCallFlushAndStepsScrub(t *testing.T) {
	dl := anonymize.NewDenylist([]string{"示例商业银行", "示例银行"})
	bus := NewAnonymizedEventBus(anonymize.NewStreamFilter(dl))

	type fakeStep struct {
		Thought string
		Output  string
	}

	var order []string
	var answerBuf strings.Builder
	var completeData AgentCompleteData

	bus.On(EventAgentFinalAnswer, func(_ context.Context, evt Event) error {
		d := evt.Data.(AgentFinalAnswerData)
		if d.Replace {
			order = append(order, "replace:"+d.Content)
			answerBuf.Reset()
		}
		if d.Content != "" {
			order = append(order, "answer:"+d.Content)
			answerBuf.WriteString(d.Content)
		}
		return nil
	})
	bus.On(EventAgentToolCall, func(_ context.Context, evt Event) error {
		d := evt.Data.(AgentToolCallData)
		order = append(order, "tool_call:"+d.Hint)
		return nil
	})
	bus.On(EventAgentToolResult, func(_ context.Context, evt Event) error {
		d := evt.Data.(AgentToolResultData)
		order = append(order, "tool_result:"+d.Output+"|"+d.Data["bank"].(string))
		return nil
	})
	bus.On(EventAgentComplete, func(_ context.Context, evt Event) error {
		completeData = evt.Data.(AgentCompleteData)
		order = append(order, "complete")
		return nil
	})

	ctx := context.Background()

	// Partial bank fragment held back, then Replace retracts it cleanly.
	_ = bus.Emit(ctx, Event{
		ID:   "ans-r1",
		Type: EventAgentFinalAnswer,
		Data: AgentFinalAnswerData{Content: "示例商"},
	})
	_ = bus.Emit(ctx, Event{
		ID:   "ans-r1",
		Type: EventAgentFinalAnswer,
		Data: AgentFinalAnswerData{Replace: true, Content: "业银行替换稿"},
	})
	// Tool call flushes ans-r1 preamble BEFORE tool_call fires.
	_ = bus.Emit(ctx, Event{
		ID:   "tc-1",
		Type: EventAgentToolCall,
		Data: AgentToolCallData{ToolName: "search", Hint: "查询示例银行"},
	})
	// Tool result scrubbed belt-and-suspenders.
	_ = bus.Emit(ctx, Event{
		ID:   "tr-1",
		Type: EventAgentToolResult,
		Data: AgentToolResultData{
			ToolName: "search",
			Output:   "示例商业银行口径",
			Data:     map[string]any{"bank": "示例银行"},
		},
	})
	// Final answer emitted WITHOUT explicit Done:true before EventAgentComplete.
	_ = bus.Emit(ctx, Event{
		ID:   "ans-r2",
		Type: EventAgentFinalAnswer,
		Data: AgentFinalAnswerData{Content: "最终答案示"},
	})
	_ = bus.Emit(ctx, Event{
		ID:   "ans-r2",
		Type: EventAgentFinalAnswer,
		Data: AgentFinalAnswerData{Content: "例银行完毕"},
	})
	_ = bus.Emit(ctx, Event{
		ID:   "comp-1",
		Type: EventAgentComplete,
		Data: AgentCompleteData{
			FinalAnswer: "最终答案示例银行完毕",
			AgentSteps:  []fakeStep{{Thought: "思考示例商业银行", Output: "输出示例银行"}},
		},
	})

	// Verify Replace cleared "示例商" so "业银行替换稿" did NOT combine into "某银行替换稿"
	// and flushed before tool_call.
	toolCallIdx := -1
	preambleIdx := -1
	for i, item := range order {
		if strings.HasPrefix(item, "tool_call:") {
			toolCallIdx = i
			if item != "tool_call:查询某银行" {
				t.Fatalf("tool_call hint not scrubbed: %q", item)
			}
		}
		if strings.Contains(item, "业银行替换稿") || strings.Contains(item, "换稿") {
			preambleIdx = i
		}
		if strings.Contains(item, "示例") {
			t.Fatalf("bank name leaked in event %d: %q", i, item)
		}
	}
	if preambleIdx == -1 || toolCallIdx == -1 || preambleIdx > toolCallIdx {
		t.Fatalf("expected preamble flush before tool_call, order=%v", order)
	}

	// Verify ans-r2 flushed on EventAgentComplete without losing tail.
	if !strings.HasSuffix(answerBuf.String(), "最终答案某银行完毕") {
		t.Fatalf("answerBuf = %q, expected suffix 最终答案某银行完毕", answerBuf.String())
	}
	if completeData.FinalAnswer != "最终答案某银行完毕" {
		t.Fatalf("completeData.FinalAnswer = %q", completeData.FinalAnswer)
	}
	steps, ok := completeData.AgentSteps.([]fakeStep)
	if !ok || len(steps) != 1 || steps[0].Thought != "思考某银行" || steps[0].Output != "输出某银行" {
		t.Fatalf("AgentSteps not scrubbed with type preserved: %#v", completeData.AgentSteps)
	}
}

func TestAnonymizedEventBusOmittedEventIDAndChatStreamAndError(t *testing.T) {
	dl := anonymize.NewDenylist([]string{"示例银行"})
	bus := NewAnonymizedEventBus(anonymize.NewStreamFilter(dl))

	var ans strings.Builder
	var chatStream strings.Builder
	var chatComplete string
	var errMsg string

	bus.On(EventAgentFinalAnswer, func(_ context.Context, evt Event) error {
		if evt.ID == "" {
			t.Errorf("handler received empty evt.ID")
		}
		ans.WriteString(evt.Data.(AgentFinalAnswerData).Content)
		return nil
	})
	bus.On(EventChatStream, func(_ context.Context, evt Event) error {
		chatStream.WriteString(evt.Data.(ChatData).StreamChunk)
		return nil
	})
	bus.On(EventChatComplete, func(_ context.Context, evt Event) error {
		chatComplete = evt.Data.(ChatData).Response
		return nil
	})
	bus.On(EventError, func(_ context.Context, evt Event) error {
		errMsg = evt.Data.(ErrorData).Error
		return nil
	})

	ctx := context.Background()

	// Chunks emitted with EMPTY evt.ID (like mcpserver tests) still correlate!
	_ = bus.EmitAndWait(ctx, Event{Type: EventAgentFinalAnswer, Data: AgentFinalAnswerData{Content: "来自示"}})
	_ = bus.EmitAndWait(ctx, Event{Type: EventAgentFinalAnswer, Data: AgentFinalAnswerData{Content: "例银行"}})
	_ = bus.EmitAndWait(ctx, Event{Type: EventAgentFinalAnswer, Data: AgentFinalAnswerData{Done: true}})

	if ans.String() != "来自某银行" {
		t.Fatalf("empty-ID streaming answer = %q, want 来自某银行", ans.String())
	}

	// EventChatStream + EventChatComplete.
	_ = bus.Emit(ctx, Event{ID: "c1", Type: EventChatStream, Data: ChatData{StreamChunk: "快答示", IsStream: true}})
	_ = bus.Emit(ctx, Event{ID: "c1", Type: EventChatStream, Data: ChatData{StreamChunk: "例银行完毕", IsStream: true}})
	_ = bus.Emit(ctx, Event{ID: "c1", Type: EventChatComplete, Data: ChatData{Response: "快答示例银行完毕"}})

	if chatStream.String() != "快答某银行完毕" {
		t.Fatalf("chatStream = %q, want 快答某银行完毕", chatStream.String())
	}
	if chatComplete != "快答某银行完毕" {
		t.Fatalf("chatComplete = %q, want 快答某银行完毕", chatComplete)
	}

	// EventError flushes partial held-back answer before delivering filtered error.
	ans.Reset()
	_ = bus.Emit(ctx, Event{ID: "a-err", Type: EventAgentFinalAnswer, Data: AgentFinalAnswerData{Content: "半截示例"}})
	_ = bus.Emit(ctx, Event{Type: EventError, Data: ErrorData{Error: "示例银行连接失败"}})

	if ans.String() != "半截示例" {
		t.Fatalf("partial answer before error = %q, want 半截示例", ans.String())
	}
	if errMsg != "某银行连接失败" {
		t.Fatalf("errMsg = %q, want 某银行连接失败", errMsg)
	}
}

func TestAnonymizedEventBusConcurrentEmit(t *testing.T) {
	dl := anonymize.NewDenylist([]string{"示例商业银行", "示例银行"})
	bus := NewAnonymizedEventBus(anonymize.NewStreamFilter(dl))

	var mu sync.Mutex
	collected := make(map[string]*strings.Builder)
	bus.On(EventAgentFinalAnswer, func(_ context.Context, evt Event) error {
		mu.Lock()
		defer mu.Unlock()
		b, ok := collected[evt.ID]
		if !ok {
			b = &strings.Builder{}
			collected[evt.ID] = b
		}
		b.WriteString(evt.Data.(AgentFinalAnswerData).Content)
		return nil
	})

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := "s-" + string(rune('a'+idx))
			for _, chunk := range []string{"示", "例商业", "银行"} {
				_ = bus.Emit(context.Background(), Event{
					ID:   id,
					Type: EventAgentFinalAnswer,
					Data: AgentFinalAnswerData{Content: chunk},
				})
			}
			_ = bus.Emit(context.Background(), Event{
				ID:   id,
				Type: EventAgentFinalAnswer,
				Data: AgentFinalAnswerData{Done: true},
			})
		}(i)
	}
	wg.Wait()

	for i := 0; i < 8; i++ {
		id := "s-" + string(rune('a'+i))
		if got := collected[id].String(); got != "某银行" {
			t.Fatalf("stream %s = %q, want 某银行", id, got)
		}
	}
}

func TestAnonymizedEventBusReferencesAndPromptRequired(t *testing.T) {
	dl := anonymize.NewDenylist([]string{"示例商业银行", "示例银行"})
	bus := NewAnonymizedEventBus(anonymize.NewStreamFilter(dl))

	type fakeSearchRef struct {
		ID                string
		KnowledgeTitle    string
		KnowledgeFilename string
		Content           string
		MatchedContent    string
		ImageInfo         string
	}

	var gotRefs []*fakeSearchRef
	var gotPrompt AgentPromptRequiredData
	var gotComplete AgentCompleteData

	bus.On(EventAgentReferences, func(_ context.Context, evt Event) error {
		data := evt.Data.(AgentReferencesData)
		typed, ok := data.References.([]*fakeSearchRef)
		if !ok {
			t.Fatalf("References lost concrete slice type: %T", data.References)
		}
		gotRefs = typed
		return nil
	})
	bus.On(EventAgentPromptRequired, func(_ context.Context, evt Event) error {
		gotPrompt = evt.Data.(AgentPromptRequiredData)
		return nil
	})
	bus.On(EventAgentComplete, func(_ context.Context, evt Event) error {
		gotComplete = evt.Data.(AgentCompleteData)
		return nil
	})

	ctx := context.Background()
	origRef := &fakeSearchRef{
		ID:                "chunk-1",
		KnowledgeTitle:    "示例商业银行EAST口径.xlsx",
		KnowledgeFilename: "示例银行_EAST.xlsx",
		Content:           "取自示　例 银 行核心系统",
		MatchedContent:    "示例商业银行贷款余额",
		ImageInfo:         `[{"url":"https://img/1","caption":"示例银行截图"}]`,
	}

	if err := bus.Emit(ctx, Event{
		ID:   "ref-1",
		Type: EventAgentReferences,
		Data: AgentReferencesData{
			References: []*fakeSearchRef{origRef},
			Iteration:  1,
		},
	}); err != nil {
		t.Fatalf("Emit references err: %v", err)
	}

	if err := bus.Emit(ctx, Event{
		ID:   "prompt-1",
		Type: EventAgentPromptRequired,
		Data: AgentPromptRequiredData{
			PendingID: "p-1",
			Kind:      "ask_user",
			Request:   json.RawMessage(`{"question":"请选择要查询的银行口径","options":["示例商业银行","示例银行"]}`),
		},
	}); err != nil {
		t.Fatalf("Emit prompt err: %v", err)
	}

	if err := bus.Emit(ctx, Event{
		ID:   "comp-1",
		Type: EventAgentComplete,
		Data: AgentCompleteData{
			FinalAnswer:   "汇总完毕",
			KnowledgeRefs: []interface{}{origRef},
		},
	}); err != nil {
		t.Fatalf("Emit complete err: %v", err)
	}

	if len(gotRefs) != 1 {
		t.Fatalf("gotRefs len = %d, want 1", len(gotRefs))
	}
	if gotRefs[0].KnowledgeTitle != "某银行EAST口径.xlsx" ||
		gotRefs[0].KnowledgeFilename != "某银行_EAST.xlsx" ||
		gotRefs[0].Content != "取自某银行核心系统" ||
		gotRefs[0].MatchedContent != "某银行贷款余额" ||
		strings.Contains(gotRefs[0].ImageInfo, "示例") {
		t.Fatalf("EventAgentReferences leaked bank name: %+v", gotRefs[0])
	}
	// Original struct must remain unmutated.
	if origRef.KnowledgeTitle != "示例商业银行EAST口径.xlsx" {
		t.Fatalf("original ref mutated: %+v", origRef)
	}

	// Verify EventAgentPromptRequired scrubbed JSON cleanly and kept valid JSON.
	if strings.Contains(string(gotPrompt.Request), "示例") {
		t.Fatalf("EventAgentPromptRequired leaked bank name: %s", string(gotPrompt.Request))
	}
	var parsedPrompt map[string]any
	if err := json.Unmarshal(gotPrompt.Request, &parsedPrompt); err != nil {
		t.Fatalf("scrubbed Request is not valid JSON: %v (%s)", err, string(gotPrompt.Request))
	}
	opts, _ := parsedPrompt["options"].([]any)
	if len(opts) != 2 || opts[0] != "某银行" || opts[1] != "某银行" {
		t.Fatalf("unexpected scrubbed options: %+v", opts)
	}

	// Verify EventAgentComplete.KnowledgeRefs was also scrubbed while keeping concrete pointer type.
	if len(gotComplete.KnowledgeRefs) != 1 {
		t.Fatalf("complete KnowledgeRefs len = %d, want 1", len(gotComplete.KnowledgeRefs))
	}
	compRef, ok := gotComplete.KnowledgeRefs[0].(*fakeSearchRef)
	if !ok || compRef.KnowledgeTitle != "某银行EAST口径.xlsx" {
		t.Fatalf("complete KnowledgeRefs[0] = %#v", gotComplete.KnowledgeRefs[0])
	}
}
