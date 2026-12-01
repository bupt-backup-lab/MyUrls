package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func prepareRun(t *testing.T) {
	t.Helper()
	previousLogger, previousAddr, previousPort, previousMode := logger, redisAddr, port, gin.Mode()
	previousStorageType, previousSQLiteFile := storageType, sqliteFile
	t.Cleanup(func() {
		logger, redisAddr, port = previousLogger, previousAddr, previousPort
		storageType, sqliteFile = previousStorageType, previousSQLiteFile
		gin.SetMode(previousMode)
	})
	t.Chdir(t.TempDir())
	logger = zap.NewNop().Sugar()
}

func TestRunReturnsListenError(t *testing.T) {
	prepareRun(t)

	listener, err := net.Listen("tcp", ":0")
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })

	redisAddr = miniredis.RunT(t).Addr()
	port = fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)

	require.ErrorIs(t, run(context.Background()), syscall.EADDRINUSE)
}

func TestRunReturnsRedisPingError(t *testing.T) {
	prepareRun(t)

	server := miniredis.RunT(t)
	redisAddr = server.Addr()
	server.Close()

	require.ErrorContains(t, run(context.Background()), "redis ping failed")
}

func TestRunWithSQLiteNeedsNoRedis(t *testing.T) {
	prepareRun(t)

	listener, err := net.Listen("tcp", ":0")
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })

	redisAddr = "127.0.0.1:1"
	storageType = storageTypeSQLite
	sqliteFile = filepath.Join(t.TempDir(), "nested", "myurls.db")
	port = fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)

	// Reaching the listen error proves the storage came up.
	require.ErrorIs(t, run(context.Background()), syscall.EADDRINUSE)
	require.FileExists(t, sqliteFile)
}

func TestRunShutsDownWhenContextIsDone(t *testing.T) {
	prepareRun(t)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port = fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)
	require.NoError(t, listener.Close())
	storageType = storageTypeSQLite
	sqliteFile = filepath.Join(t.TempDir(), "myurls.db")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	require.Eventually(t, func() bool {
		conn, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err == nil {
			conn.Close()
		}
		return err == nil
	}, 5*time.Second, 10*time.Millisecond)

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after the context was done")
	}
}

func TestRunRejectsUnsupportedStorageType(t *testing.T) {
	prepareRun(t)

	storageType = "memcached"

	require.ErrorContains(t, run(context.Background()), `unsupported storage type "memcached"`)
}

func TestCORSMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("default allows all origins and answers preflight", func(t *testing.T) {
		router := gin.New()
		router.Use(corsMiddleware("*"))
		router.POST("/short", func(c *gin.Context) { c.Status(http.StatusOK) })

		preflight := httptest.NewRequest(http.MethodOptions, "/short", nil)
		preflight.Header.Set("Access-Control-Request-Headers", "Content-Type, X-Custom")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, preflight)

		require.Equal(t, http.StatusNoContent, rec.Code)
		require.Equal(t, "*", rec.Header().Get("Access-Control-Allow-Origin"))
		require.Equal(t, "GET, POST, OPTIONS", rec.Header().Get("Access-Control-Allow-Methods"))
		require.Equal(t, "Content-Type, X-Custom", rec.Header().Get("Access-Control-Allow-Headers"))
		require.Empty(t, rec.Header().Get("Vary"))

		req := httptest.NewRequest(http.MethodPost, "/short", nil)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "*", rec.Header().Get("Access-Control-Allow-Origin"))
	})

	t.Run("specific origin sets Vary header", func(t *testing.T) {
		router := gin.New()
		router.Use(corsMiddleware("https://sub.example.com"))
		router.GET("/ok", func(c *gin.Context) { c.Status(http.StatusOK) })

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ok", nil))

		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "https://sub.example.com", rec.Header().Get("Access-Control-Allow-Origin"))
		require.Equal(t, "Origin", rec.Header().Get("Vary"))
	})

	t.Run("none disables CORS headers", func(t *testing.T) {
		router := gin.New()
		router.Use(corsMiddleware("none"))
		router.GET("/ok", func(c *gin.Context) { c.Status(http.StatusOK) })

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ok", nil))

		require.Equal(t, http.StatusOK, rec.Code)
		require.Empty(t, rec.Header().Get("Access-Control-Allow-Origin"))
	})
}

func TestParseEnvironsReadsCORSOrigin(t *testing.T) {
	previous := corsAllowOrigin
	t.Cleanup(func() { corsAllowOrigin = previous })

	t.Setenv("MYURLS_CORS_ALLOW_ORIGIN", "none")
	require.NoError(t, parseEnvirons())
	require.Equal(t, "none", corsAllowOrigin)
}
