package schedule

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/0xMinomus/coora-backend/internal/realtime"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	repo        Repository
	broadcaster realtime.Broadcaster
}

func NewHandler(repo Repository, broadcaster realtime.Broadcaster) *Handler {
	return &Handler{repo: repo, broadcaster: broadcaster}
}

func (h *Handler) RegisterRoutes(wsGroup *gin.RouterGroup) {
	wsGroup.GET("/schedules", h.listSchedules)
	wsGroup.POST("/schedules", h.createSchedule)
	wsGroup.PATCH("/schedules/:scheduleId", h.updateSchedule)
	wsGroup.DELETE("/schedules/:scheduleId", h.deleteSchedule)

	wsGroup.GET("/availabilities", h.listAvailabilities)
	wsGroup.POST("/availabilities", h.createAvailability)
	wsGroup.DELETE("/availabilities/:availabilityId", h.deleteAvailability)

	wsGroup.GET("/reminders", h.listReminders)
	wsGroup.POST("/reminders", h.createReminder)
	wsGroup.PATCH("/reminders/:reminderId", h.updateReminderStatus)
}

func (h *Handler) listSchedules(c *gin.Context) {
	list, err := h.repo.ListSchedules(c.Request.Context(), c.Param("workspaceId"))
	if err != nil {
		httputil.InternalError(c, "failed to list schedules")
		return
	}
	httputil.JSON(c, http.StatusOK, list)
}

func (h *Handler) createSchedule(c *gin.Context) {
	var req struct {
		Title          string    `json:"title"`
		Description    string    `json:"description"`
		StartsAt       time.Time `json:"starts_at"`
		EndsAt         time.Time `json:"ends_at"`
		LocationOrLink string    `json:"location_or_link"`
		Color          string    `json:"color"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Title) == "" {
		httputil.BadRequest(c, "validation_error", "title, starts_at, and ends_at are required")
		return
	}
	if utf8.RuneCountInString(strings.TrimSpace(req.Title)) > 200 ||
		utf8.RuneCountInString(strings.TrimSpace(req.Description)) > 5000 ||
		utf8.RuneCountInString(strings.TrimSpace(req.LocationOrLink)) > 500 ||
		utf8.RuneCountInString(strings.TrimSpace(req.Color)) > 32 {
		httputil.BadRequest(c, "validation_error", "title, description, location_or_link, or color exceeds maximum length")
		return
	}
	if !httputil.IsSafeURLOrText(req.LocationOrLink, false) {
		httputil.BadRequest(c, "validation_error", "location_or_link uses an unsafe URL scheme")
		return
	}
	if !req.EndsAt.After(req.StartsAt) {
		httputil.BadRequest(c, "validation_error", ErrInvalidTimeRange.Error())
		return
	}
	wsID := c.Param("workspaceId")
	userID := auth.UserID(c)
	s, err := h.repo.CreateSchedule(c.Request.Context(), wsID, userID, req.Title, req.Description, req.LocationOrLink, req.Color, req.StartsAt, req.EndsAt)
	if err != nil {
		httputil.InternalError(c, "failed to create schedule")
		return
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "schedule.created", userID, s)
	}
	httputil.JSON(c, http.StatusCreated, s)
}

func (h *Handler) updateSchedule(c *gin.Context) {
	schedID := c.Param("scheduleId")
	if !httputil.RequireUUID(c, schedID, "scheduleId") {
		return
	}
	var req struct {
		Title          *string    `json:"title"`
		Description    *string    `json:"description"`
		StartsAt       *time.Time `json:"starts_at"`
		EndsAt         *time.Time `json:"ends_at"`
		LocationOrLink *string    `json:"location_or_link"`
		Color          *string    `json:"color"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	if req.Title != nil && (strings.TrimSpace(*req.Title) == "" || utf8.RuneCountInString(strings.TrimSpace(*req.Title)) > 200) {
		httputil.BadRequest(c, "validation_error", "title must be 1..200 characters")
		return
	}
	if req.Description != nil && utf8.RuneCountInString(strings.TrimSpace(*req.Description)) > 5000 {
		httputil.BadRequest(c, "validation_error", "description exceeds 5000 characters")
		return
	}
	if req.LocationOrLink != nil {
		if utf8.RuneCountInString(strings.TrimSpace(*req.LocationOrLink)) > 500 || !httputil.IsSafeURLOrText(*req.LocationOrLink, false) {
			httputil.BadRequest(c, "validation_error", "location_or_link is invalid or uses an unsafe URL scheme")
			return
		}
	}
	if req.Color != nil && utf8.RuneCountInString(strings.TrimSpace(*req.Color)) > 32 {
		httputil.BadRequest(c, "validation_error", "color exceeds 32 characters")
		return
	}
	wsID := c.Param("workspaceId")
	userID := auth.UserID(c)
	s, err := h.repo.UpdateSchedule(c.Request.Context(), wsID, schedID, req.Title, req.Description, req.LocationOrLink, req.Color, req.StartsAt, req.EndsAt)
	if err != nil {
		switch {
		case errors.Is(err, ErrScheduleNotFound):
			httputil.NotFound(c, "not_found", "schedule not found")
		case errors.Is(err, ErrInvalidTimeRange):
			httputil.BadRequest(c, "validation_error", err.Error())
		default:
			httputil.InternalError(c, "failed to update schedule")
		}
		return
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "schedule.updated", userID, s)
	}
	httputil.JSON(c, http.StatusOK, s)
}

func (h *Handler) deleteSchedule(c *gin.Context) {
	wsID := c.Param("workspaceId")
	schedID := c.Param("scheduleId")
	if !httputil.RequireUUID(c, schedID, "scheduleId") {
		return
	}
	if err := h.repo.DeleteSchedule(c.Request.Context(), wsID, schedID); err != nil {
		if errors.Is(err, ErrScheduleNotFound) {
			httputil.NotFound(c, "not_found", "schedule not found")
			return
		}
		httputil.InternalError(c, "failed to delete schedule")
		return
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "schedule.deleted", auth.UserID(c), gin.H{"id": schedID})
	}
	httputil.JSON(c, http.StatusOK, gin.H{"deleted": true})
}

func (h *Handler) listAvailabilities(c *gin.Context) {
	list, err := h.repo.ListAvailabilities(c.Request.Context(), c.Param("workspaceId"))
	if err != nil {
		httputil.InternalError(c, "failed to list availabilities")
		return
	}
	httputil.JSON(c, http.StatusOK, list)
}

func (h *Handler) createAvailability(c *gin.Context) {
	var req struct {
		SlotStart time.Time `json:"slot_start"`
		SlotEnd   time.Time `json:"slot_end"`
		Status    string    `json:"status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "slot_start and slot_end are required")
		return
	}
	if !req.SlotEnd.After(req.SlotStart) {
		httputil.BadRequest(c, "validation_error", "slot_end must be after slot_start")
		return
	}
	if req.Status != "" && req.Status != "available" && req.Status != "maybe" && req.Status != "unavailable" {
		httputil.BadRequest(c, "validation_error", "status must be available, maybe, or unavailable")
		return
	}
	wsID := c.Param("workspaceId")
	userID := auth.UserID(c)
	a, err := h.repo.CreateAvailability(c.Request.Context(), wsID, userID, req.SlotStart, req.SlotEnd, req.Status)
	if err != nil {
		httputil.InternalError(c, "failed to create availability")
		return
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "schedule.availability_created", userID, a)
	}
	httputil.JSON(c, http.StatusCreated, a)
}

func (h *Handler) deleteAvailability(c *gin.Context) {
	wsID := c.Param("workspaceId")
	availID := c.Param("availabilityId")
	if !httputil.RequireUUID(c, availID, "availabilityId") {
		return
	}
	if err := h.repo.DeleteAvailability(c.Request.Context(), wsID, availID, auth.UserID(c)); err != nil {
		if errors.Is(err, ErrAvailabilityNotFound) {
			httputil.NotFound(c, "not_found", "availability slot not found")
			return
		}
		httputil.InternalError(c, "failed to delete availability")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{"deleted": true})
}

func (h *Handler) listReminders(c *gin.Context) {
	list, err := h.repo.ListReminders(c.Request.Context(), c.Param("workspaceId"))
	if err != nil {
		httputil.InternalError(c, "failed to list reminders")
		return
	}
	httputil.JSON(c, http.StatusOK, list)
}

func (h *Handler) createReminder(c *gin.Context) {
	var req struct {
		TargetType string    `json:"target_type"`
		TargetID   string    `json:"target_id"`
		RemindAt   time.Time `json:"remind_at"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.TargetType != "task" && req.TargetType != "schedule") || req.TargetID == "" || req.RemindAt.IsZero() {
		httputil.BadRequest(c, "validation_error", "target_type (task|schedule), target_id, and remind_at are required")
		return
	}
	if !httputil.RequireUUID(c, req.TargetID, "target_id") {
		return
	}
	rm, err := h.repo.CreateReminder(c.Request.Context(), c.Param("workspaceId"), req.TargetType, req.TargetID, req.RemindAt)
	if err != nil {
		if errors.Is(err, ErrReminderTargetNotFound) {
			httputil.NotFound(c, "not_found", "reminder target not found in workspace")
			return
		}
		httputil.InternalError(c, "failed to create reminder")
		return
	}
	httputil.JSON(c, http.StatusCreated, rm)
}

func (h *Handler) updateReminderStatus(c *gin.Context) {
	reminderID := c.Param("reminderId")
	if !httputil.RequireUUID(c, reminderID, "reminderId") {
		return
	}
	var req struct {
		DeliveryStatus string `json:"delivery_status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.DeliveryStatus != "pending" && req.DeliveryStatus != "sent" && req.DeliveryStatus != "cancelled") {
		httputil.BadRequest(c, "validation_error", "delivery_status must be pending, sent, or cancelled")
		return
	}
	rm, err := h.repo.UpdateReminderStatus(c.Request.Context(), c.Param("workspaceId"), reminderID, req.DeliveryStatus)
	if err != nil {
		if errors.Is(err, ErrReminderNotFound) {
			httputil.NotFound(c, "not_found", "reminder not found")
			return
		}
		httputil.InternalError(c, "failed to update reminder")
		return
	}
	httputil.JSON(c, http.StatusOK, rm)
}
