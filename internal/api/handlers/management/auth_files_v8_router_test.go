package management

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func newV8AndV0AuthRouter(h *Handler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	v8 := router.Group("/v8/management", func(c *gin.Context) {
		c.Set(ConfigV8ContextKey, true)
		c.Next()
	})
	v8.POST("/credentials", h.UploadAuthFileV8)
	v8.DELETE("/credentials", h.DeleteAuthFileV8)
	v8.GET("/credentials", h.ListAuthFiles)

	router.POST("/v0/management/auth-files", h.UploadAuthFile)
	router.DELETE("/v0/management/auth-files", h.DeleteAuthFile)
	router.GET("/v0/management/auth-files", h.ListAuthFiles)
	return router
}

func performUploadRequest(t *testing.T, router http.Handler, basePath string, multipartMode bool, files map[string]string, fileOrder []string) *httptest.ResponseRecorder {
	t.Helper()
	if !multipartMode {
		if len(fileOrder) != 1 {
			t.Fatalf("raw upload requires exactly 1 file, got %d", len(fileOrder))
		}
		name := fileOrder[0]
		req := httptest.NewRequest(http.MethodPost, basePath+"?name="+name, strings.NewReader(files[name]))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for index, name := range fileOrder {
		part, errPart := writer.CreateFormFile(fmt.Sprintf("file_%02d", index), name)
		if errPart != nil {
			t.Fatalf("CreateFormFile(%s): %v", name, errPart)
		}
		if _, errWrite := part.Write([]byte(files[name])); errWrite != nil {
			t.Fatalf("write multipart(%s): %v", name, errWrite)
		}
	}
	if errClose := writer.Close(); errClose != nil {
		t.Fatalf("close multipart writer: %v", errClose)
	}
	req := httptest.NewRequest(http.MethodPost, basePath, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}
