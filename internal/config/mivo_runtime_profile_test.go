package config_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type composeFile struct {
	Services map[string]composeService `yaml:"services"`
}

type composeService struct {
	Image       string      `yaml:"image"`
	Command     interface{} `yaml:"command"`
	Environment interface{} `yaml:"environment"`
	Deploy      *struct {
		Resources struct {
			Reservations struct {
				Devices []struct {
					Driver       string   `yaml:"driver"`
					Capabilities []string `yaml:"capabilities"`
				} `yaml:"devices"`
			} `yaml:"reservations"`
		} `yaml:"resources"`
	} `yaml:"deploy"`
	Profiles []string `yaml:"profiles"`
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	require.NoError(t, err)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find repo root containing go.mod")
		}
		dir = parent
	}
}

func parseEnvMap(raw interface{}) map[string]string {
	out := make(map[string]string)
	switch v := raw.(type) {
	case []interface{}:
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				continue
			}
			if idx := strings.IndexByte(s, '='); idx > 0 {
				out[s[:idx]] = s[idx+1:]
			}
		}
	case map[string]interface{}:
		for k, val := range v {
			if val == nil {
				out[k] = ""
			} else {
				out[k] = strings.TrimSpace(toString(val))
			}
		}
	}
	return out
}

func toString(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case bool:
		return strconv.FormatBool(x)
	default:
		return ""
	}
}

func commandString(raw interface{}) string {
	switch v := raw.(type) {
	case string:
		return v
	case []interface{}:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, " ")
	default:
		return ""
	}
}

// resolveDefaultInt extracts the numeric default from either "2" or "${VAR:-2}".
func resolveDefaultInt(t *testing.T, val string) int {
	t.Helper()
	val = strings.TrimSpace(val)
	if n, err := strconv.Atoi(val); err == nil {
		return n
	}
	re := regexp.MustCompile(`^\$\{[^:}]+:-([0-9]+)\}$`)
	m := re.FindStringSubmatch(val)
	require.Len(t, m, 2, "expected literal int or ${VAR:-N}, got %q", val)
	n, err := strconv.Atoi(m[1])
	require.NoError(t, err)
	return n
}

func extractFlagInt(t *testing.T, cmd, flag string) int {
	t.Helper()
	re := regexp.MustCompile(regexp.QuoteMeta(flag) + `(?:\s+|=)(\S+)`)
	m := re.FindStringSubmatch(cmd)
	require.Len(t, m, 2, "command %q missing required flag %s", cmd, flag)
	return resolveDefaultInt(t, m[1])
}

func TestMivoRTX5060ComposeProfile(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "docker-compose.mivo.yml"))
	require.NoError(t, err, "docker-compose.mivo.yml must exist at repository root")

	var cf composeFile
	require.NoError(t, yaml.Unmarshal(raw, &cf))

	// 1. Required Phase 1 services are present and NOT hidden behind profiles.
	requiredServices := []string{"postgres", "redis", "minio", "docreader", "app", "frontend", "bge-m3", "bge-reranker"}
	for _, name := range requiredServices {
		svc, ok := cf.Services[name]
		require.True(t, ok, "docker-compose.mivo.yml must define service %q", name)
		assert.Empty(t, svc.Profiles, "core Mivo service %q must start by default without profiles", name)
	}

	// 2. Heavy / out-of-scope upstream services must NOT be started in Mivo Phase 1.
	forbiddenServices := []string{
		"searxng", "searxng-init", "neo4j", "sandbox",
		"langfuse", "langfuse-web", "langfuse-worker",
		"mcp-server", "mcp", "qdrant", "milvus", "elasticsearch",
	}
	for _, name := range forbiddenServices {
		_, exists := cf.Services[name]
		assert.False(t, exists, "docker-compose.mivo.yml must NOT include out-of-scope service %q", name)
	}

	// 3. ParadeDB PostgreSQL image
	assert.Contains(t, cf.Services["postgres"].Image, "paradedb/paradedb", "postgres must use ParadeDB image")

	// 4. RTX 5060 8GB Blackwell (sm_120 / CUDA 12.8+) embedding + rerank containers
	for _, tc := range []struct {
		service        string
		modelID        string
		maxBatchTokens int
		maxClientBatch int
	}{
		{service: "bge-m3", modelID: "BAAI/bge-m3", maxBatchTokens: 4096, maxClientBatch: 32},
		{service: "bge-reranker", modelID: "BAAI/bge-reranker-v2-m3", maxBatchTokens: 2048, maxClientBatch: 32},
	} {
		svc := cf.Services[tc.service]
		assert.Contains(t, svc.Image, "120-", "service %s must default to a Blackwell sm_120 compatible TEI image", tc.service)
		cmd := commandString(svc.Command)
		assert.Contains(t, cmd, tc.modelID, "service %s must serve %s", tc.service, tc.modelID)
		assert.Contains(t, cmd, "--dtype float16", "service %s must enforce FP16 precision for 8GB VRAM budget", tc.service)

		tokens := extractFlagInt(t, cmd, "--max-batch-tokens")
		assert.Greater(t, tokens, 0)
		assert.LessOrEqual(t, tokens, tc.maxBatchTokens, "service %s --max-batch-tokens must stay bounded for RTX 5060 8GB", tc.service)

		clientBatch := extractFlagInt(t, cmd, "--max-client-batch-size")
		assert.Greater(t, clientBatch, 0)
		assert.LessOrEqual(t, clientBatch, tc.maxClientBatch, "service %s --max-client-batch-size must stay bounded", tc.service)

		require.NotNil(t, svc.Deploy, "service %s must reserve an NVIDIA GPU", tc.service)
		require.NotEmpty(t, svc.Deploy.Resources.Reservations.Devices)
		dev := svc.Deploy.Resources.Reservations.Devices[0]
		assert.Equal(t, "nvidia", dev.Driver)
		assert.Contains(t, dev.Capabilities, "gpu")
	}

	// 5. Local CPU parsing / OCR concurrency explicitly capped at 1-2 workers.
	docreaderEnv := parseEnvMap(cf.Services["docreader"].Environment)
	for _, key := range []string{
		"DOCREADER_PREPROCESS_MAX_WORKERS",
		"DOCREADER_PDF_RENDER_MAX_WORKERS",
		"DOCREADER_GRPC_MAX_WORKERS",
		"DOCREADER_PDF_RENDER_PARALLELISM",
		"DOCREADER_MARKITDOWN_MAX_WORKERS",
	} {
		rawVal, ok := docreaderEnv[key]
		require.True(t, ok, "docreader must explicitly configure %s", key)
		val := resolveDefaultInt(t, rawVal)
		assert.GreaterOrEqual(t, val, 1, "%s must be >= 1", key)
		assert.LessOrEqual(t, val, 2, "%s must be capped to 1-2 workers for local CPU budget", key)
	}

	// 6. App container caps Asynq ingestion workers, enforces ParadeDB + MinIO,
	//    preserves optional remote MinerU config, and whitelists local GPU containers.
	appEnv := parseEnvMap(cf.Services["app"].Environment)
	for _, key := range []string{
		"WEKNORA_ASYNQ_CORE_CONCURRENCY",
		"WEKNORA_ASYNQ_SHARED_CONCURRENCY",
		"WEKNORA_ASYNQ_ENRICHMENT_CONCURRENCY",
	} {
		rawVal, ok := appEnv[key]
		require.True(t, ok, "app must explicitly cap %s", key)
		val := resolveDefaultInt(t, rawVal)
		assert.GreaterOrEqual(t, val, 1, "%s must be >= 1", key)
		assert.LessOrEqual(t, val, 2, "%s must be capped to 1-2 workers", key)
	}
	assert.Contains(t, appEnv["RETRIEVE_DRIVER"], "postgres")
	assert.Contains(t, appEnv["STORAGE_TYPE"], "minio")
	assert.Contains(t, appEnv["SSRF_WHITELIST_EXTRA"], "bge-m3")
	assert.Contains(t, appEnv["SSRF_WHITELIST_EXTRA"], "bge-reranker")
	assert.Contains(t, appEnv["SSRF_WHITELIST_EXTRA"], "minio")
	_, hasMinerU := appEnv["MINERU_API_URL"]
	assert.True(t, hasMinerU, "app must preserve optional remote MINERU_API_URL configuration")

	// 7. Frontend defaults to Mivo workbench-only mode.
	feEnv := parseEnvMap(cf.Services["frontend"].Environment)
	assert.Contains(t, feEnv["VITE_MIVO_WORKBENCH_ONLY"], "true")
}

func TestMivoEnvAndBuiltinModelsConfigLoad(t *testing.T) {
	root := repoRoot(t)

	// Verify .env.mivo.example exists and documents key RTX 5060 & CPU cap settings.
	envRaw, err := os.ReadFile(filepath.Join(root, ".env.mivo.example"))
	require.NoError(t, err, ".env.mivo.example must exist at repository root")
	envText := string(envRaw)
	for _, requiredKey := range []string{
		"MIVO_TEI_IMAGE=",
		"DOCREADER_PREPROCESS_MAX_WORKERS=",
		"DOCREADER_PDF_RENDER_MAX_WORKERS=",
		"WEKNORA_ASYNQ_CORE_CONCURRENCY=",
		"MINERU_API_URL=",
		"VITE_MIVO_WORKBENCH_ONLY=true",
	} {
		assert.Contains(t, envText, requiredKey, ".env.mivo.example must document %s", requiredKey)
	}

	// Verify config/builtin_models.mivo.yaml.example loads cleanly via LoadBuiltinModelsConfig.
	modelsPath := filepath.Join(root, "config", "builtin_models.mivo.yaml.example")
	_, err = os.Stat(modelsPath)
	require.NoError(t, err, "config/builtin_models.mivo.yaml.example must exist")

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`
		CREATE TABLE models (
			id VARCHAR(64) PRIMARY KEY,
			tenant_id INTEGER NOT NULL DEFAULT 0,
			name VARCHAR(255) NOT NULL,
			display_name VARCHAR(255) DEFAULT '',
			type VARCHAR(64) NOT NULL,
			source VARCHAR(64) NOT NULL,
			description TEXT,
			parameters TEXT,
			is_default BOOLEAN DEFAULT 0,
			is_builtin BOOLEAN DEFAULT 0,
			managed_by VARCHAR(32) DEFAULT '',
			status VARCHAR(32) DEFAULT 'active',
			created_at DATETIME,
			updated_at DATETIME,
			deleted_at DATETIME
		);
	`).Error)

	t.Setenv("BUILTIN_MODELS_CONFIG", modelsPath)
	t.Setenv("EMBEDDING_BASE_URL", "http://bge-m3:80/v1")
	t.Setenv("EMBEDDING_API_KEY", "local-tei")
	t.Setenv("RERANK_BASE_URL", "http://bge-reranker:80")

	require.NoError(t, types.LoadBuiltinModelsConfig(context.Background(), db, filepath.Join(root, "config")))

	var models []types.Model
	require.NoError(t, db.Order("type ASC").Find(&models).Error)
	require.Len(t, models, 2, "Mivo Phase 1 builtin models config must register exactly BAAI/bge-m3 and BAAI/bge-reranker-v2-m3")

	byType := make(map[types.ModelType]types.Model, len(models))
	for _, m := range models {
		byType[m.Type] = m
	}

	embed, ok := byType[types.ModelTypeEmbedding]
	require.True(t, ok, "must register default Embedding model")
	assert.Equal(t, "BAAI/bge-m3", embed.Name)
	assert.True(t, embed.IsDefault)
	assert.Equal(t, 1024, embed.Parameters.EmbeddingParameters.Dimension, "BAAI/bge-m3 must lock dimension to 1024")
	assert.Equal(t, "http://bge-m3:80/v1", embed.Parameters.BaseURL)

	rerank, ok := byType[types.ModelTypeRerank]
	require.True(t, ok, "must register default Rerank model")
	assert.Equal(t, "BAAI/bge-reranker-v2-m3", rerank.Name)
	assert.True(t, rerank.IsDefault)
	assert.Equal(t, "huggingface_tei", rerank.Parameters.Provider)
	assert.Equal(t, "http://bge-reranker:80", rerank.Parameters.BaseURL)
}
