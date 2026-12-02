package docparser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMinerUEnvFallbackURL(t *testing.T) {
	t.Run("explicit override wins over MINERU_API_URL", func(t *testing.T) {
		t.Setenv("MINERU_API_URL", "https://env-mineru.example.com/")
		got := ResolveMinerUEndpoint(map[string]string{
			"mineru_endpoint": "https://override-mineru.example.com/",
		})
		assert.Equal(t, "https://override-mineru.example.com", got)
	})

	t.Run("falls back to MINERU_API_URL when override is empty", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}))
		defer srv.Close()

		t.Setenv("MINERU_API_URL", srv.URL+"/")
		utils.SetSSRFWhitelistFromRaw("127.0.0.1")
		t.Cleanup(func() { utils.SetSSRFWhitelistFromRaw("") })

		assert.Equal(t, srv.URL, ResolveMinerUEndpoint(nil))

		reader := NewMinerUReader(nil)
		assert.Equal(t, srv.URL, reader.endpoint)

		// Empty content returns validation error instead of "endpoint is not configured"
		res, err := reader.Read(context.Background(), &types.ReadRequest{FileName: "scan.pdf", FileType: "pdf"})
		require.NoError(t, err)
		assert.Equal(t, "no file content provided", res.Error)
	})

	t.Run("unconfigured when both override and MINERU_API_URL are empty", func(t *testing.T) {
		t.Setenv("MINERU_API_URL", "")
		assert.Empty(t, ResolveMinerUEndpoint(nil))
		ok, msg := (&mineruEngine{}).CheckAvailable(true, nil)
		assert.False(t, ok)
		assert.Contains(t, msg, "not configured")
	})
}
