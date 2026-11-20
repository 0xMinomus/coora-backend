package workspace

import (
	"errors"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const ContextRoleKey = "workspace_role"

func RequireMember(repo Repository) gin.HandlerFunc {
	return func(c *gin.Context) {
		wsID := c.Param("workspaceId")
		if _, err := uuid.Parse(wsID); err != nil {
			httputil.BadRequest(c, "validation_error", "invalid workspaceId UUID")
			return
		}
		role, err := repo.GetMemberRole(c.Request.Context(), wsID, auth.UserID(c))
		if err != nil {
			if errors.Is(err, ErrForbidden) {
				httputil.Forbidden(c, "forbidden", "you do not have access to this workspace")
				return
			}
			httputil.InternalError(c, "failed to verify workspace membership")
			return
		}
		c.Set(ContextRoleKey, role)
		c.Next()
	}
}

func RequireOwner() gin.HandlerFunc {
	return func(c *gin.Context) {
		role, _ := c.Get(ContextRoleKey)
		if role != "owner" {
			httputil.Forbidden(c, "forbidden", "workspace owner permission required")
			return
		}
		c.Next()
	}
}
