package httpapi

import (
	"encoding/json"
	"net/http"
)

// Envelope types per design doc.

type DataEnvelope struct {
	Data any `json:"data"`
}

type ListMeta struct {
	Count      int     `json:"count"`
	NextCursor *string `json:"nextCursor"`
}

type ListEnvelope struct {
	Data any      `json:"data"`
	Meta ListMeta `json:"meta"`
}

type ErrorDetail struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

type ErrorEnvelope struct {
	Error ErrorDetail `json:"error"`
}

func WriteJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(DataEnvelope{Data: data})
}

func WriteList(w http.ResponseWriter, data any, count int, nextCursor *string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(ListEnvelope{
		Data: data,
		Meta: ListMeta{Count: count, NextCursor: nextCursor},
	})
}

func WriteError(w http.ResponseWriter, status int, code, message string, details map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(ErrorEnvelope{
		Error: ErrorDetail{Code: code, Message: message, Details: details},
	})
}

// Standard error codes from design doc.
const (
	ErrValidationFailed  = "KM_VALIDATION_FAILED"
	ErrNotFound          = "KM_NOT_FOUND"
	ErrConflict          = "KM_CONFLICT"
	ErrWikiBusy          = "KM_WIKI_BUSY"
	ErrStorageError      = "KM_STORAGE_ERROR"
	ErrLLMNotConfigured  = "KM_LLM_NOT_CONFIGURED"
	ErrLLMRequestFailed  = "KM_LLM_REQUEST_FAILED"
	ErrJobFailed         = "KM_JOB_FAILED"
	ErrJobInterrupted    = "KM_JOB_INTERRUPTED"
	ErrInternalError     = "KM_INTERNAL_ERROR"
)
