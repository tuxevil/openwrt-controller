package handlers

import (
	"database/sql"
	"errors"
	"net/http"

	"openwrt-controller/internal/services"
)

func ListSentinelNotificationsHandler(w http.ResponseWriter, r *http.Request) {
	unreadOnly := r.URL.Query().Get("unread") != "false"
	items, err := services.ListSentinelNotifications(sentinelSchemaFromRequest(r), unreadOnly, parseSentinelLimit(r))
	if err != nil {
		writeSentinelError(w, http.StatusInternalServerError, "LIST_FAILED", "could not list Sentinel notifications")
		return
	}
	writeSentinelJSON(w, http.StatusOK, map[string]interface{}{"data": items})
}

func AckSentinelNotificationHandler(w http.ResponseWriter, r *http.Request) {
	notificationID := r.PathValue("notification_id")
	if !parseSentinelID(w, notificationID) {
		return
	}
	err := services.AckSentinelNotification(sentinelSchemaFromRequest(r), notificationID, GetUsernameFromReq(r))
	if errors.Is(err, sql.ErrNoRows) {
		writeSentinelError(w, http.StatusNotFound, "NOT_FOUND", "Sentinel notification not found")
		return
	}
	if err != nil {
		writeSentinelError(w, http.StatusInternalServerError, "ACK_FAILED", "could not acknowledge Sentinel notification")
		return
	}
	writeSentinelJSON(w, http.StatusOK, map[string]interface{}{"status": "acknowledged"})
}
