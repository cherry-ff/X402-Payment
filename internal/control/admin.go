package control

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/captain/x402-payment/internal/registry"
	"github.com/gin-gonic/gin"
)

type updateProviderStatusRequest struct {
	Status registry.ProviderStatus `json:"status"`
}

func (h *Handler) RegisterAdminRoutes(group *gin.RouterGroup, adminToken string) {
	group.Use(requirePlatformAdmin(adminToken))
	group.GET("/providers", h.listProviders)
	group.GET("/providers/:providerID", h.getProvider)
	group.PUT("/providers/:providerID/status", h.updateProviderStatus)
	group.GET("/recovery/provider-managed", h.getProviderManagedRecoveryStatus)
	group.GET("/metrics", h.getAdminMetrics)
	group.GET("/metrics/prometheus", h.getAdminMetricsPrometheus)
}

func (h *Handler) listProviders(c *gin.Context) {
	if h.providers == nil {
		respondNotImplemented(c, "provider list")
		return
	}

	limit, err := parseListLimit(c)
	if err != nil {
		respondJSONError(c, http.StatusBadRequest, "invalid_limit", err.Error())
		return
	}
	createdAfter, err := parseOptionalTimeQuery(c, "created_after")
	if err != nil {
		respondJSONError(c, http.StatusBadRequest, "invalid_created_after", err.Error())
		return
	}
	createdBefore, err := parseOptionalTimeQuery(c, "created_before")
	if err != nil {
		respondJSONError(c, http.StatusBadRequest, "invalid_created_before", err.Error())
		return
	}

	items, err := h.providers.ListProviders(c.Request.Context(), registry.ProviderQuery{
		Status:        c.Query("status"),
		Limit:         limit + 1,
		Cursor:        c.Query("cursor"),
		CreatedAfter:  createdAfter,
		CreatedBefore: createdBefore,
	})
	if err != nil {
		respondServiceError(c, "provider_list_failed", err)
		return
	}

	nextCursor := ""
	if len(items) > limit {
		nextCursor = registry.EncodeProviderCursor(items[limit-1])
		items = items[:limit]
	}

	c.JSON(http.StatusOK, ProviderListResponse{
		StatusFilter: c.Query("status"),
		Items:        items,
		Limit:        limit,
		NextCursor:   nextCursor,
		Meta: QueryMeta{
			Limit:      limit,
			NextCursor: nextCursor,
		},
	})
}

func requirePlatformAdmin(adminToken string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if strings.TrimSpace(adminToken) == "" {
			respondNotImplemented(c, "platform admin auth")
			c.Abort()
			return
		}

		header := strings.TrimSpace(c.GetHeader("Authorization"))
		if header == "" {
			respondJSONError(c, http.StatusUnauthorized, "missing_authorization", "Authorization header is required")
			c.Abort()
			return
		}
		if !strings.HasPrefix(strings.ToLower(header), "bearer ") {
			respondJSONError(c, http.StatusUnauthorized, "invalid_authorization", "Authorization must use Bearer token")
			c.Abort()
			return
		}
		token := strings.TrimSpace(header[len("Bearer "):])
		if token != strings.TrimSpace(adminToken) {
			respondJSONError(c, http.StatusForbidden, "admin_auth_failed", "platform admin token is invalid")
			c.Abort()
			return
		}
		c.Next()
	}
}

func (h *Handler) updateProviderStatus(c *gin.Context) {
	if h.providers == nil {
		respondNotImplemented(c, "provider status update")
		return
	}

	var req updateProviderStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondJSONError(c, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	provider, err := h.providers.UpdateProviderStatus(c.Request.Context(), c.Param("providerID"), req.Status)
	if err != nil {
		respondServiceError(c, "provider_status_update_failed", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"provider": provider,
		"status":   "updated",
	})
}

func (h *Handler) getProviderManagedRecoveryStatus(c *gin.Context) {
	if h.recoveryStatus == nil {
		respondNotImplemented(c, "provider-managed recovery status")
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"provider_managed_recovery": h.recoveryStatus(),
	})
}

func (h *Handler) getAdminMetrics(c *gin.Context) {
	if h.adminMetrics == nil {
		respondNotImplemented(c, "admin metrics")
		return
	}

	metrics, err := h.adminMetrics(c.Request.Context())
	if err != nil {
		respondServiceError(c, "admin_metrics_failed", err)
		return
	}

	body := gin.H{
		"metrics": metrics,
	}
	if h.recoveryStatus != nil {
		body["provider_managed_recovery"] = h.recoveryStatus()
	}
	c.JSON(http.StatusOK, body)
}

type providerManagedRecoveryMetrics struct {
	Enabled           bool       `json:"enabled"`
	IntervalSeconds   int        `json:"interval_seconds"`
	BatchSize         int        `json:"batch_size"`
	LastRunStartedAt  *time.Time `json:"last_run_started_at,omitempty"`
	LastRunFinishedAt *time.Time `json:"last_run_finished_at,omitempty"`
	LastRunScanned    int        `json:"last_run_scanned"`
	LastRunSucceeded  int        `json:"last_run_succeeded"`
	LastRunFailed     int        `json:"last_run_failed"`
	LastRunPending    int        `json:"last_run_pending"`
	LastRunSkipped    int        `json:"last_run_skipped"`
	LastRunErrored    int        `json:"last_run_errored"`
	TotalRuns         int        `json:"total_runs"`
	TotalSucceeded    int        `json:"total_succeeded"`
	TotalFailed       int        `json:"total_failed"`
	TotalPending      int        `json:"total_pending"`
	TotalSkipped      int        `json:"total_skipped"`
	TotalErrored      int        `json:"total_errored"`
	ConsecutiveErrors int        `json:"consecutive_errors"`
}

func (h *Handler) getAdminMetricsPrometheus(c *gin.Context) {
	if h.adminMetrics == nil {
		respondNotImplemented(c, "admin metrics")
		return
	}

	rawMetrics, err := h.adminMetrics(c.Request.Context())
	if err != nil {
		respondServiceError(c, "admin_metrics_failed", err)
		return
	}
	metrics, err := coerceAdminMetrics(rawMetrics)
	if err != nil {
		respondServiceError(c, "admin_metrics_failed", err)
		return
	}

	var builder strings.Builder
	writePrometheusGauge(&builder, "x402_platform_metrics_generated_at_unix", float64(metrics.GeneratedAt.UTC().Unix()))
	writePrometheusGauge(&builder, "x402_platform_providers_total", float64(metrics.Providers.Total))
	writePrometheusGauge(&builder, "x402_platform_providers_active", float64(metrics.Providers.Active))
	writePrometheusGauge(&builder, "x402_platform_providers_suspended", float64(metrics.Providers.Suspended))
	writePrometheusGauge(&builder, "x402_platform_providers_disabled", float64(metrics.Providers.Disabled))
	writePrometheusGauge(&builder, "x402_platform_providers_draft", float64(metrics.Providers.Draft))
	writePrometheusGauge(&builder, "x402_platform_settlements_pending_reservations", float64(metrics.Settlements.PendingReservations))
	writePrometheusGauge(&builder, "x402_platform_settlements_unknown", float64(metrics.Settlements.UnknownSettlements))
	writePrometheusGauge(&builder, "x402_platform_settlements_provider_managed_pending_result", float64(metrics.Settlements.ProviderManagedPendingResult))

	if h.recoveryStatus != nil {
		recovery, err := coerceProviderManagedRecoveryMetrics(h.recoveryStatus())
		if err != nil {
			respondServiceError(c, "admin_metrics_failed", err)
			return
		}
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_enabled", boolGauge(recovery.Enabled))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_interval_seconds", float64(recovery.IntervalSeconds))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_batch_size", float64(recovery.BatchSize))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_last_run_scanned", float64(recovery.LastRunScanned))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_last_run_succeeded", float64(recovery.LastRunSucceeded))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_last_run_failed", float64(recovery.LastRunFailed))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_last_run_pending", float64(recovery.LastRunPending))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_last_run_skipped", float64(recovery.LastRunSkipped))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_last_run_errored", float64(recovery.LastRunErrored))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_total_runs", float64(recovery.TotalRuns))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_total_succeeded", float64(recovery.TotalSucceeded))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_total_failed", float64(recovery.TotalFailed))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_total_pending", float64(recovery.TotalPending))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_total_skipped", float64(recovery.TotalSkipped))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_total_errored", float64(recovery.TotalErrored))
		writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_consecutive_errors", float64(recovery.ConsecutiveErrors))
		if recovery.LastRunStartedAt != nil {
			writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_last_run_started_at_unix", float64(recovery.LastRunStartedAt.UTC().Unix()))
		}
		if recovery.LastRunFinishedAt != nil {
			writePrometheusGauge(&builder, "x402_platform_provider_managed_recovery_last_run_finished_at_unix", float64(recovery.LastRunFinishedAt.UTC().Unix()))
		}
	}

	c.Data(http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", []byte(builder.String()))
}

func coerceAdminMetrics(value any) (registry.AdminMetrics, error) {
	var metrics registry.AdminMetrics
	if err := coerceJSONValue(value, &metrics); err != nil {
		return registry.AdminMetrics{}, err
	}
	return metrics, nil
}

func coerceProviderManagedRecoveryMetrics(value any) (providerManagedRecoveryMetrics, error) {
	var recovery providerManagedRecoveryMetrics
	if err := coerceJSONValue(value, &recovery); err != nil {
		return providerManagedRecoveryMetrics{}, err
	}
	return recovery, nil
}

func coerceJSONValue(value any, target any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal metrics payload: %w", err)
	}
	if err := json.Unmarshal(encoded, target); err != nil {
		return fmt.Errorf("unmarshal metrics payload: %w", err)
	}
	return nil
}

func writePrometheusGauge(builder *strings.Builder, name string, value float64) {
	builder.WriteString(name)
	builder.WriteByte(' ')
	builder.WriteString(strconv.FormatFloat(value, 'f', -1, 64))
	builder.WriteByte('\n')
}

func boolGauge(value bool) float64 {
	if value {
		return 1
	}
	return 0
}
