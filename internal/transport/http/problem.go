package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5/middleware"
)

// ProblemDetails implements RFC 9457 (application/problem+json).
type ProblemDetails struct {
	Type           string `json:"type"`
	Title          string `json:"title"`
	Status         int    `json:"status"`
	Detail         string `json:"detail"`
	Instance       string `json:"instance,omitempty"`
	RequestID      string `json:"request_id,omitempty"`
	DatasetVersion string `json:"dataset_version,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, datasetVersion string, payload any) {
	if datasetVersion != "" {
		w.Header().Set("X-Dataset-Version", datasetVersion)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// writeCacheableJSON serializes JSON once, attaches a deterministic weak ETag scoped by
// dataset_version, and responds with 304 Not Modified when If-None-Match matches.
func writeCacheableJSON(w http.ResponseWriter, r *http.Request, status int, datasetVersion string, payload any) {
	writeCacheableTypedJSON(w, r, status, "application/json; charset=utf-8", datasetVersion, payload)
}

func writeCacheableTypedJSON(w http.ResponseWriter, r *http.Request, status int, contentType, datasetVersion string, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		writeProblem(w, r, http.StatusInternalServerError, "encode-error", "Internal Server Error", "Failed to serialize response.")
		return
	}

	sum := sha256.Sum256(body)
	etag := fmt.Sprintf(`W/"%s-%s"`, datasetVersion, hex.EncodeToString(sum[:8]))

	if datasetVersion != "" {
		w.Header().Set("X-Dataset-Version", datasetVersion)
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age=300")

	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func etagMatches(ifNoneMatch, currentETag string) bool {
	inm := strings.TrimSpace(ifNoneMatch)
	if inm == "" {
		return false
	}
	if inm == "*" {
		return true
	}
	normCurrent := strings.TrimPrefix(currentETag, "W/")
	for candidate := range strings.SplitSeq(inm, ",") {
		c := strings.TrimSpace(candidate)
		if c == currentETag || strings.TrimPrefix(c, "W/") == normCurrent {
			return true
		}
	}
	return false
}

// decodeStrictJSON enforces payload size bounds, rejects unknown fields (critical for clinical
// payloads so typos like "weight" vs "weight_kg" are never silently dropped), and rejects
// trailing tokens after the primary JSON object.
func decodeStrictJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func writeProblem(w http.ResponseWriter, r *http.Request, status int, errType, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(ProblemDetails{
		Type:      "https://rxguard.dev/problems/" + errType,
		Title:     title,
		Status:    status,
		Detail:    detail,
		Instance:  r.URL.Path,
		RequestID: middleware.GetReqID(r.Context()),
	})
}
