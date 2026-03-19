package main

import (
	"context"
	"net/http"

	"github.com/captain/x402-payment/internal/config"
	x402facade "github.com/captain/x402-payment/internal/x402"
	"github.com/gin-gonic/gin"
)

type contextPinger interface {
	PingContext(ctx context.Context) error
}

type x402Initializer interface {
	Initialize(ctx context.Context) error
}

func registerSystemRoutes(router *gin.Engine, cfg config.Config, db contextPinger, payments x402Initializer) {
	router.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":                        "ok",
			"x402_network":                  cfg.X402Network,
			"http_addr":                     cfg.HTTPAddr,
			"mysql_configured":              cfg.MySQLDSN != "",
			"admin_configured":              cfg.PlatformAdminToken != "",
			"provider_registration_guarded": cfg.ProviderRegistrationToken != "",
			"facilitator_configured":        cfg.FacilitatorURL != "",
		})
	})
	router.GET("/readyz", newReadyHandler(db, payments, true))
	router.GET("/readyz/control", newReadyHandler(db, nil, false))
	router.GET("/readyz/relay", newReadyHandler(db, payments, true))
}

func newReadyHandler(db contextPinger, payments x402Initializer, requireRelay bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db != nil {
			if err := db.PingContext(c.Request.Context()); err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{
					"status":      "not_ready",
					"scope":       readyScope(requireRelay),
					"db_ready":    false,
					"relay_ready": !requireRelay,
					"error":       err.Error(),
				})
				return
			}
		}
		if requireRelay && payments != nil {
			if err := payments.Initialize(c.Request.Context()); err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{
					"status":      "not_ready",
					"scope":       readyScope(requireRelay),
					"db_ready":    true,
					"relay_ready": false,
					"error":       err.Error(),
				})
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{
			"status":      "ready",
			"scope":       readyScope(requireRelay),
			"db_ready":    true,
			"relay_ready": !requireRelay || payments != nil,
		})
	}
}

func readyScope(requireRelay bool) string {
	if requireRelay {
		return "relay"
	}
	return "control"
}

var _ x402Initializer = (*x402facade.Service)(nil)
