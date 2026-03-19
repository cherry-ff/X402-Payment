package control

import (
	"net/http"

	"github.com/captain/x402-payment/internal/registry"
	"github.com/gin-gonic/gin"
)

func (h *Handler) submitManifest(c *gin.Context) {
	if h.manifests == nil {
		respondNotImplemented(c, "manifest submission")
		return
	}

	var manifest registry.PaidInterfaceManifest
	if err := c.ShouldBindJSON(&manifest); err != nil {
		respondJSONError(c, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	manifest.ProviderID = c.Param("providerID")
	created, err := h.manifests.SubmitManifest(c.Request.Context(), manifest)
	if err != nil {
		respondServiceError(c, "manifest_submit_failed", err)
		return
	}

	c.JSON(http.StatusCreated, created)
}

func (h *Handler) listManifests(c *gin.Context) {
	if h.manifests == nil {
		respondNotImplemented(c, "manifest listing")
		return
	}

	manifests, err := h.manifests.ListManifests(c.Request.Context(), c.Param("providerID"))
	if err != nil {
		respondServiceError(c, "manifest_list_failed", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"items": manifests})
}

func (h *Handler) publishManifest(c *gin.Context) {
	if h.manifests == nil {
		respondNotImplemented(c, "manifest publish")
		return
	}

	route, err := h.manifests.PublishManifest(c.Request.Context(), c.Param("providerID"), c.Param("interfaceID"))
	if err != nil {
		respondServiceError(c, "manifest_publish_failed", err)
		return
	}

	c.JSON(http.StatusOK, route)
}

func (h *Handler) unpublishManifest(c *gin.Context) {
	if h.manifests == nil {
		respondNotImplemented(c, "manifest unpublish")
		return
	}

	if err := h.manifests.UnpublishManifest(c.Request.Context(), c.Param("providerID"), c.Param("interfaceID")); err != nil {
		respondServiceError(c, "manifest_unpublish_failed", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"provider_id":  c.Param("providerID"),
		"interface_id": c.Param("interfaceID"),
		"status":       "unpublished",
	})
}
