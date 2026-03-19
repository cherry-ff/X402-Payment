package control

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func (h *Handler) listRoutes(c *gin.Context) {
	if h.manifests == nil {
		respondNotImplemented(c, "published route listing")
		return
	}

	routes, err := h.manifests.ListPublishedRoutes(c.Request.Context(), c.Param("providerID"))
	if err != nil {
		respondServiceError(c, "route_list_failed", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"items": routes})
}
