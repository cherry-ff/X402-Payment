package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

type fakePinger struct {
	err error
}

func (p fakePinger) PingContext(ctx context.Context) error {
	_ = ctx
	return p.err
}

type fakeInitializer struct {
	err error
}

func (i fakeInitializer) Initialize(ctx context.Context) error {
	_ = ctx
	return i.err
}

func TestReadyHandlerReturns200WhenDependenciesAreReady(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/readyz", newReadyHandler(fakePinger{}, fakeInitializer{}, true))

	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
}

func TestReadyHandlerReturns503WhenDependencyPingFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/readyz", newReadyHandler(fakePinger{err: errors.New("db unavailable")}, fakeInitializer{}, true))

	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", rec.Code)
	}
}

func TestRelayReadyHandlerReturns503WhenX402InitFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/readyz/relay", newReadyHandler(fakePinger{}, fakeInitializer{err: errors.New("facilitator unavailable")}, true))

	req := httptest.NewRequest(http.MethodGet, "/readyz/relay", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", rec.Code)
	}
}

func TestControlReadyHandlerIgnoresX402Init(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/readyz/control", newReadyHandler(fakePinger{}, fakeInitializer{err: errors.New("facilitator unavailable")}, false))

	req := httptest.NewRequest(http.MethodGet, "/readyz/control", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
}
