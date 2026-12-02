package indexscheduler

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const testSchemaDDL = `
CREATE TABLE knowledge_bases (
	id VARCHAR(64) PRIMARY KEY,
	tenant_id INTEGER NOT NULL DEFAULT 1,
	name VARCHAR(255) NOT NULL DEFAULT '',
	type VARCHAR(32) NOT NULL DEFAULT 'document',
	space_type VARCHAR(32) NOT NULL DEFAULT 'department_project',
	index_schedule_mode VARCHAR(16) NOT NULL DEFAULT 'realtime',
	index_cron_expr VARCHAR(64) NOT NULL DEFAULT '',
	chunking_config TEXT NOT NULL DEFAULT '{}',
	image_processing_config TEXT NOT NULL DEFAULT '{}',
	embedding_model_id VARCHAR(64) NOT NULL DEFAULT '',
	summary_model_id VARCHAR(64) NOT NULL DEFAULT '',
	cos_config TEXT NOT NULL DEFAULT '{}',
	vlm_config TEXT NOT NULL DEFAULT '{}',
	asr_config TEXT NOT NULL DEFAULT '{}',
	question_generation_config TEXT NULL,
	indexing_strategy TEXT NULL,
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
CREATE TABLE knowledges (
	id VARCHAR(64) PRIMARY KEY,
	tenant_id INTEGER NOT NULL DEFAULT 1,
	knowledge_base_id VARCHAR(64) NOT NULL DEFAULT '',
	creator_id VARCHAR(64) NOT NULL DEFAULT '',
	type VARCHAR(32) NOT NULL DEFAULT 'file',
	title VARCHAR(255) NOT NULL DEFAULT '',
	file_name VARCHAR(255) NOT NULL DEFAULT '',
	file_type VARCHAR(32) NOT NULL DEFAULT 'pdf',
	file_path VARCHAR(512) NOT NULL DEFAULT '',
	parse_status VARCHAR(32) NOT NULL DEFAULT 'pending_index',
	enable_status VARCHAR(32) NOT NULL DEFAULT 'disabled',
	error_message TEXT NOT NULL DEFAULT '',
	metadata TEXT,
	custom_metadata TEXT NOT NULL DEFAULT '{}',
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
`

type recordedTask struct {
	task *asynq.Task
	opts []asynq.Option
}

type fakeEnqueuer struct {
	mu    sync.Mutex
	tasks []recordedTask
	err   error
}

func (f *fakeEnqueuer) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.tasks = append(f.tasks, recordedTask{task: task, opts: opts})
	return &asynq.TaskInfo{ID: "task-" + task.Type(), Queue: types.QueueDefault}, nil
}

func (f *fakeEnqueuer) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tasks = nil
}

func (f *fakeEnqueuer) payloads(t *testing.T) []types.DocumentProcessPayload {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]types.DocumentProcessPayload, 0, len(f.tasks))
	for _, rec := range f.tasks {
		require.Equal(t, types.TypeDocumentProcess, rec.task.Type())
		var p types.DocumentProcessPayload
		require.NoError(t, json.Unmarshal(rec.task.Payload(), &p))
		out = append(out, p)
	}
	return out
}

type fakeInspector struct {
	queued map[string]struct{}
}

func (f fakeInspector) CancelTasksForKnowledge(context.Context, string) (int, int, error) {
	return 0, 0, nil
}
func (f fakeInspector) HasQueuedTasksForKnowledge(_ context.Context, id string) (bool, error) {
	_, ok := f.queued[id]
	return ok, nil
}
func (f fakeInspector) QueuedKnowledgeIDs(context.Context) (map[string]struct{}, error) {
	return f.queued, nil
}
func (f fakeInspector) HasQueuedDeleteTasksForKnowledge(context.Context, string) (bool, error) {
	return false, nil
}
func (f fakeInspector) QueueStats(context.Context) ([]types.QueueStat, bool, error) {
	return nil, false, nil
}
func (f fakeInspector) WorkerServerStats(context.Context) ([]types.WorkerServerStat, bool, error) {
	return nil, false, nil
}

func setupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(testSchemaDDL).Error)
	return db
}

func TestCronSchedulerDispatchesOnlyInConfiguredWindow(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	require.NoError(t, db.Exec(
		`INSERT INTO knowledge_bases (id, tenant_id, name, index_schedule_mode, index_cron_expr)
		 VALUES ('space-cron', 1, 'Nightly Space', 'cron', '0 2 * * *'),
		        ('space-realtime', 1, 'Live Space', 'realtime', '')`,
	).Error)

	require.NoError(t, db.Exec(
		`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, type, file_name, file_type, file_path, parse_status)
		 VALUES ('doc-cron-1', 1, 'space-cron', 'file', 'spec.pdf', 'pdf', 'minio://b/1.pdf', 'pending_index'),
		        ('doc-cron-2', 1, 'space-cron', 'file', 'notes.md', 'md', 'minio://b/2.md', 'pending_index'),
		        ('doc-cron-queued', 1, 'space-cron', 'file', 'already.pdf', 'pdf', 'minio://b/3.pdf', 'pending_index'),
		        ('doc-cron-done', 1, 'space-cron', 'file', 'done.pdf', 'pdf', 'minio://b/4.pdf', 'completed'),
		        ('doc-rt-1', 1, 'space-realtime', 'file', 'live.pdf', 'pdf', 'minio://b/5.pdf', 'pending_index')`,
	).Error)

	q := &fakeEnqueuer{}
	insp := fakeInspector{queued: map[string]struct{}{"doc-cron-queued": {}}}
	sched := NewScheduler(db, nil, q, insp)

	// 1. Outside window (01:59): nothing dispatched.
	n, err := sched.Tick(ctx, time.Date(2026, 12, 2, 1, 59, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, 0, n)
	assert.Empty(t, q.payloads(t))

	// 2. Inside window (02:00): only the 2 unqueued pending_index docs in space-cron dispatch.
	n, err = sched.Tick(ctx, time.Date(2026, 12, 2, 2, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	payloads := q.payloads(t)
	require.Len(t, payloads, 2)
	ids := []string{payloads[0].KnowledgeID, payloads[1].KnowledgeID}
	assert.ElementsMatch(t, []string{"doc-cron-1", "doc-cron-2"}, ids)
	assert.Equal(t, "space-cron", payloads[0].KnowledgeBaseID)
	assert.NotEmpty(t, payloads[0].FilePath)

	// 3. Past window (02:01): nothing dispatched.
	q.reset()
	n, err = sched.Tick(ctx, time.Date(2026, 12, 2, 2, 1, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, 0, n)
	assert.Empty(t, q.payloads(t))

	// 4. Explicit DispatchSpacePendingDocuments dispatches waiting docs immediately (e.g., cron -> realtime switch).
	q.reset()
	n, err = sched.DispatchSpacePendingDocuments(ctx, "space-cron", time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.Len(t, q.payloads(t), 2)
}

func TestFilterOutCronScheduledPendingProtectsCronSpacesOnly(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	require.NoError(t, db.Exec(
		`INSERT INTO knowledge_bases (id, tenant_id, name, index_schedule_mode, index_cron_expr)
		 VALUES ('space-cron', 1, 'Nightly Space', 'cron', '0 2 * * *'),
		        ('space-realtime', 1, 'Live Space', 'realtime', '')`,
	).Error)

	candidates := []types.Knowledge{
		{ID: "doc-cron-pending", KnowledgeBaseID: "space-cron", ParseStatus: types.ParseStatusPendingIndex},
		{ID: "doc-cron-processing", KnowledgeBaseID: "space-cron", ParseStatus: types.ParseStatusProcessing},
		{ID: "doc-rt-pending", KnowledgeBaseID: "space-realtime", ParseStatus: types.ParseStatusPendingIndex},
	}

	kept, skipped := FilterOutCronScheduledPending(ctx, db, candidates)
	assert.Equal(t, 1, skipped)
	require.Len(t, kept, 2)
	assert.ElementsMatch(t, []string{"doc-cron-processing", "doc-rt-pending"}, []string{kept[0].ID, kept[1].ID})

	// Empty KB IDs (legacy minimal test tables) must pass through untouched without error.
	legacyOnly := []types.Knowledge{{ID: "legacy-pending", KnowledgeBaseID: "", ParseStatus: types.ParseStatusPending}}
	keptLegacy, skippedLegacy := FilterOutCronScheduledPending(ctx, db, legacyOnly)
	assert.Equal(t, 0, skippedLegacy)
	require.Len(t, keptLegacy, 1)
	assert.Equal(t, "legacy-pending", keptLegacy[0].ID)
}

func TestRetryTransientFailedDocumentsBoundedAndSelective(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	require.NoError(t, db.Exec(
		`INSERT INTO knowledge_bases (id, tenant_id, name, index_schedule_mode, index_cron_expr)
		 VALUES ('space-rt', 1, 'Live Space', 'realtime', ''),
		        ('space-cron', 1, 'Nightly Space', 'cron', '0 2 * * *')`,
	).Error)

	oldTime := time.Now().Add(-15 * time.Minute)
	recentTime := time.Now().Add(-10 * time.Second)

	insertDoc := func(id, kbID, status, errMsg, meta string, updatedAt time.Time) {
		require.NoError(t, db.Exec(
			`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, type, file_name, file_type, file_path, parse_status, error_message, metadata, updated_at)
			 VALUES (?, 1, ?, 'file', ?, 'pdf', ?, ?, ?, ?, ?)`,
			id, kbID, id+".pdf", "minio://b/"+id+".pdf", status, errMsg, meta, updatedAt,
		).Error)
	}

	insertDoc("doc-transient-rt", "space-rt", types.ParseStatusFailedIndex, "DocReader OCR timeout: context deadline exceeded", `{}`, oldTime)
	insertDoc("doc-transient-cron", "space-cron", types.ParseStatusFailedIndex, "embedding service 503 unavailable", `{}`, oldTime)
	insertDoc("doc-permanent", "space-rt", types.ParseStatusFailedIndex, "unsupported file type: exe", `{}`, oldTime)
	insertDoc("doc-exhausted", "space-rt", types.ParseStatusFailedIndex, "DocReader timeout", `{"mivo_auto_retry_count":"3"}`, oldTime)
	insertDoc("doc-cooldown", "space-rt", types.ParseStatusFailedIndex, "DocReader timeout", `{}`, recentTime)

	q := &fakeEnqueuer{}
	policy := RetryPolicy{
		MaxRetries: 3,
		Cooldown:   5 * time.Minute,
	}

	retried := RetryTransientFailedDocuments(ctx, db, nil, q, fakeInspector{}, policy)
	assert.Equal(t, 2, retried)

	// Only realtime transient failure is immediately enqueued; cron retry awaits Cron window in pending_index.
	payloads := q.payloads(t)
	require.Len(t, payloads, 1)
	assert.Equal(t, "doc-transient-rt", payloads[0].KnowledgeID)

	readState := func(id string) (status, errMsg string, retryCount int) {
		var row types.Knowledge
		require.NoError(t, db.Where("id = ?", id).First(&row).Error)
		return row.ParseStatus, row.ErrorMessage, AutoRetryCount(&row)
	}

	st, msg, cnt := readState("doc-transient-rt")
	assert.Equal(t, types.ParseStatusPendingIndex, st)
	assert.Empty(t, msg)
	assert.Equal(t, 1, cnt)

	st, msg, cnt = readState("doc-transient-cron")
	assert.Equal(t, types.ParseStatusPendingIndex, st)
	assert.Empty(t, msg)
	assert.Equal(t, 1, cnt)

	st, msg, cnt = readState("doc-permanent")
	assert.Equal(t, types.ParseStatusFailedIndex, st)
	assert.Contains(t, msg, "unsupported file type")
	assert.Equal(t, 0, cnt)

	st, _, cnt = readState("doc-exhausted")
	assert.Equal(t, types.ParseStatusFailedIndex, st)
	assert.Equal(t, 3, cnt)

	st, _, cnt = readState("doc-cooldown")
	assert.Equal(t, types.ParseStatusFailedIndex, st)
	assert.Equal(t, 0, cnt)

	// Manual re-index resets the auto-retry counter cleanly.
	var exhausted types.Knowledge
	require.NoError(t, db.Where("id = ?", "doc-exhausted").First(&exhausted).Error)
	ResetAutoRetryMetadata(&exhausted)
	assert.Equal(t, 0, AutoRetryCount(&exhausted))
}
