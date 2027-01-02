package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"openwrt-controller/internal/services"
)

type sentinelIgnoreRuleToggleRequest struct {
	Enabled bool `json:"enabled"`
}

func ListSentinelIgnoreRulesHandler(w http.ResponseWriter, r *http.Request) {
	source := r.URL.Query().Get("source")
	activeOnly := r.URL.Query().Get("active") == "true"
	rules, err := services.ListSentinelIgnoreRules(sentinelSchemaFromRequest(r), source, activeOnly)
	if err != nil {
		writeSentinelError(w, http.StatusInternalServerError, "LIST_FAILED", "could not list Sentinel ignore rules")
		return
	}
	writeSentinelJSON(w, http.StatusOK, map[string]interface{}{"data": rules})
}

func CreateSentinelIgnoreRuleHandler(w http.ResponseWriter, r *http.Request) {
	var input services.SentinelIgnoreRuleInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeSentinelError(w, http.StatusBadRequest, "INVALID_JSON", "invalid ignore rule payload")
		return
	}
	rule, err := services.CreateSentinelIgnoreRule(sentinelSchemaFromRequest(r), input, GetUsernameFromReq(r))
	if err != nil {
		writeSentinelError(w, http.StatusBadRequest, "INVALID_RULE", err.Error())
		return
	}
	writeSentinelJSON(w, http.StatusCreated, rule)
}

func UpdateSentinelIgnoreRuleHandler(w http.ResponseWriter, r *http.Request) {
	ruleID := r.PathValue("rule_id")
	if !parseSentinelID(w, ruleID) {
		return
	}
	var req sentinelIgnoreRuleToggleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeSentinelError(w, http.StatusBadRequest, "INVALID_JSON", "invalid ignore rule update payload")
		return
	}
	rule, err := services.SetSentinelIgnoreRuleEnabled(sentinelSchemaFromRequest(r), ruleID, req.Enabled)
	if errors.Is(err, sql.ErrNoRows) {
		writeSentinelError(w, http.StatusNotFound, "NOT_FOUND", "Sentinel ignore rule not found")
		return
	}
	if err != nil {
		writeSentinelError(w, http.StatusInternalServerError, "UPDATE_FAILED", "could not update Sentinel ignore rule")
		return
	}
	writeSentinelJSON(w, http.StatusOK, rule)
}

func DeleteSentinelIgnoreRuleHandler(w http.ResponseWriter, r *http.Request) {
	ruleID := r.PathValue("rule_id")
	if !parseSentinelID(w, ruleID) {
		return
	}
	if err := services.DeleteSentinelIgnoreRule(sentinelSchemaFromRequest(r), ruleID); err != nil {
		writeSentinelError(w, http.StatusInternalServerError, "DELETE_FAILED", "could not delete Sentinel ignore rule")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
