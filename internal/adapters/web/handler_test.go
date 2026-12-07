package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	webadapter "github.com/fpawel/kudoretro/internal/adapters/web"
)

func TestHandlerServesProductLandingPage(t *testing.T) {
	handler, err := webadapter.NewHandler()
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if got := response.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if !strings.Contains(response.Body.String(), "KudoRetro") {
		t.Error("landing page does not contain the product name")
	}
}
