//go:build windows

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNativeFolderPickerEndpoint(t *testing.T) {
	oldPicker := runWindowsFolderPicker
	t.Cleanup(func() { runWindowsFolderPicker = oldPicker })
	runWindowsFolderPicker = func(_ context.Context, target, initial string) (string, bool, error) {
		if target != "destination" || initial != `D:\Música` {
			t.Fatalf("argumentos inesperados: target=%q initial=%q", target, initial)
		}
		return `D:\Salidas\CDJ`, true, nil
	}

	handler := apiHandler(newApplication(tools{}), "test-token", "127.0.0.1:1234", func() {})
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:1234/api/pick-folder",
		strings.NewReader(`{"target":"destination","initialPath":"D:\\Música"}`))
	request.Header.Set("Authorization", "Bearer test-token")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("respuesta inesperada: %d %s", response.Code, response.Body)
	}
	var result struct {
		Available bool   `json:"available"`
		Path      string `json:"path"`
		Selected  bool   `json:"selected"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.Available || result.Path != `D:\Salidas\CDJ` || !result.Selected {
		t.Fatalf("seleccion inesperada: %+v", result)
	}
}

func TestNativeFolderPickerRejectsInvalidTarget(t *testing.T) {
	called := false
	oldPicker := runWindowsFolderPicker
	t.Cleanup(func() { runWindowsFolderPicker = oldPicker })
	runWindowsFolderPicker = func(context.Context, string, string) (string, bool, error) {
		called = true
		return "", false, nil
	}

	handler := apiHandler(newApplication(tools{}), "test-token", "127.0.0.1:1234", func() {})
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:1234/api/pick-folder",
		strings.NewReader(`{"target":"other"}`))
	request.Header.Set("Authorization", "Bearer test-token")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || called {
		t.Fatalf("se permitio un objetivo invalido: %d, invocado=%v", response.Code, called)
	}
}
