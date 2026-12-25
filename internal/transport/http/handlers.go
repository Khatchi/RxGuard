package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Khatchi/rxguard/internal/app"
	"github.com/Khatchi/rxguard/internal/domain/cds/metrics"
	"github.com/Khatchi/rxguard/internal/infra/observability"
	"github.com/Khatchi/rxguard/internal/transport/http/fhir"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
)

type ReadinessChecker interface {
	Ping(ctx context.Context) error
}

type Server struct {
	svc       *app.Service
	logger    *slog.Logger
	readiness []ReadinessChecker
	metrics   *observability.Metrics
	version   string
}

type RouterOptions struct {
	Readiness          []ReadinessChecker
	KeyStore           KeyLookup
	RateLimiter        Limiter
	RateLimitCfg       RateLimitConfig
	Metrics            *observability.Metrics
	CORSAllowedOrigins []string
	Version            string
	EnableTracing      bool
	DisableAuth        bool
}

func NewRouter(svc *app.Service, logger *slog.Logger, opts RouterOptions) http.Handler {
	ver := strings.TrimSpace(opts.Version)
	if ver == "" {
		ver = "dev"
	}
	s := &Server{
		svc:       svc,
		logger:    logger,
		readiness: opts.Readiness,
		metrics:   opts.Metrics,
		version:   ver,
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)
	r.Use(SecurityHeaders())
	if len(opts.CORSAllowedOrigins) > 0 {
		r.Use(CORS(opts.CORSAllowedOrigins))
	}
	r.Use(middleware.Timeout(30 * time.Second))
	if opts.EnableTracing {
		r.Use(observability.TracingMiddleware("rxguard-api"))
	}
	if opts.Metrics != nil {
		r.Use(opts.Metrics.HTTPMiddleware())
	}
	r.Use(PHISafeLogger(logger))

	// Public operational & API documentation endpoints (unauthenticated & exempt from rate limits).
	r.Get("/healthz", s.handleHealthz)
	r.Get("/readyz", s.handleReadyz)
	r.Get("/openapi.yaml", s.handleOpenAPISpec)
	r.Get("/docs", s.handleDocsUI)
	if opts.Metrics != nil {
		r.Handle("/metrics", opts.Metrics.Handler())
	}

	applyProtected := func(r chi.Router) {
		// Security invariant: Auth MUST execute BEFORE RateLimit so tier quotas apply accurately.
		if !opts.DisableAuth && opts.KeyStore != nil {
			r.Use(APIKeyAuth(opts.KeyStore, logger))
		}
		if opts.RateLimiter != nil {
			cfg := opts.RateLimitCfg
			if len(cfg.Limits) == 0 {
				cfg = DefaultRateLimitConfig()
			}
			r.Use(RateLimit(opts.RateLimiter, cfg, logger))
		}
	}

	r.Route("/v1", func(r chi.Router) {
		applyProtected(r)

		r.Get("/datasets/current", s.handleGetCurrentDataset)
		r.Post("/codes/resolve", s.handleResolveCodes)

		r.Get("/drugs/search", s.handleSearchDrugs)
		r.Get("/drugs/rxcui/{rxcui}", s.handleGetDrugByRxCUI)
		r.Get("/drugs/{id}", s.handleGetDrug)
		r.Get("/drugs/{id}/products", s.handleListDrugProducts)
		r.Get("/substances/{id}", s.handleGetSubstance)

		r.Route("/cds", func(r chi.Router) {
			r.Post("/metrics/calculate", s.handleCalculateMetrics)
			r.Post("/interactions/check", s.handleCheckInteractions)
			r.Post("/dosing/evaluate", s.handleEvaluateDosing)
			r.Post("/allergies/check", s.handleCheckAllergies)
			r.Post("/pgx/check", s.handleCheckPGx)
			r.Post("/duplications/check", s.handleCheckDuplications)
			r.Post("/regimen-review", s.handleReviewRegimen)
		})
	})

	// HL7 FHIR R4 read-only interoperability endpoints (protected by identical auth & rate limiting).
	r.Route("/fhir/r4", func(r chi.Router) {
		applyProtected(r)
		r.Get("/MedicationKnowledge/{id}", s.handleGetFHIRMedicationKnowledge)
	})

	return r
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, "", map[string]any{
		"status":  "ok",
		"service": "rxguard-api",
		"version": s.version,
	})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	for _, c := range s.readiness {
		if err := c.Ping(ctx); err != nil {
			writeProblem(w, r, http.StatusServiceUnavailable, "dependency-unavailable", "Service Not Ready", "One or more backing dependencies failed health check.")
			return
		}
	}
	writeJSON(w, http.StatusOK, "", map[string]any{"status": "ready"})
}

func (s *Server) handleGetCurrentDataset(w http.ResponseWriter, r *http.Request) {
	info, err := s.svc.GetActiveDataset(r.Context())
	if err != nil {
		s.handleServiceError(w, r, err)
		return
	}
	writeCacheableJSON(w, r, http.StatusOK, info.VersionID, info)
}

func (s *Server) handleSearchDrugs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.ParseInt(q.Get("limit"), 10, 32)
	offset, _ := strconv.ParseInt(q.Get("offset"), 10, 32)

	res, err := s.svc.SearchDrugs(r.Context(), app.SearchParams{
		Query:       q.Get("q"),
		Route:       q.Get("route"),
		CountryCode: q.Get("country"),
		ATCPrefix:   q.Get("atc"),
		Limit:       int32(limit),
		Offset:      int32(offset),
	})
	if err != nil {
		s.handleServiceError(w, r, err)
		return
	}
	writeCacheableJSON(w, r, http.StatusOK, res.DatasetVersion, res)
}

func parseDrugLookupOptions(r *http.Request) app.DrugLookupOptions {
	q := r.URL.Query()
	includes := parseIncludes(q.Get("include"))
	incIng := len(includes) == 0 || includes["ingredients"] || includes["all"]
	incProd := includes["products"] || includes["all"]
	incMono := includes["monograph"] || includes["all"]
	prodLimit, _ := strconv.ParseInt(q.Get("products_limit"), 10, 32)
	return app.DrugLookupOptions{
		IncludeIngredients: incIng,
		IncludeProducts:    incProd,
		IncludeMonograph:   incMono,
		CountryCode:        q.Get("country"),
		ProductsLimit:      int32(prodLimit),
	}
}

func (s *Server) handleGetDrug(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeProblem(w, r, http.StatusBadRequest, "invalid-uuid", "Invalid Drug ID", "The path parameter 'id' must be a valid UUID.")
		return
	}

	detail, err := s.svc.GetDrugByID(r.Context(), id, parseDrugLookupOptions(r))
	if err != nil {
		s.handleServiceError(w, r, err)
		return
	}
	writeCacheableJSON(w, r, http.StatusOK, detail.DatasetVersion, detail)
}

func (s *Server) handleGetDrugByRxCUI(w http.ResponseWriter, r *http.Request) {
	rxcui := strings.TrimSpace(chi.URLParam(r, "rxcui"))
	if rxcui == "" {
		writeProblem(w, r, http.StatusBadRequest, "invalid-rxcui", "Invalid RxCUI", "The path parameter 'rxcui' is required.")
		return
	}

	detail, err := s.svc.GetDrugByRxCUI(r.Context(), rxcui, parseDrugLookupOptions(r))
	if err != nil {
		s.handleServiceError(w, r, err)
		return
	}
	writeCacheableJSON(w, r, http.StatusOK, detail.DatasetVersion, detail)
}

func (s *Server) handleListDrugProducts(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeProblem(w, r, http.StatusBadRequest, "invalid-uuid", "Invalid Drug ID", "The path parameter 'id' must be a valid UUID.")
		return
	}

	q := r.URL.Query()
	includes := parseIncludes(q.Get("include"))
	incMono := includes["monograph"] || includes["all"]
	limit, _ := strconv.ParseInt(q.Get("limit"), 10, 32)
	offset, _ := strconv.ParseInt(q.Get("offset"), 10, 32)

	page, err := s.svc.ListDrugProducts(r.Context(), id, q.Get("country"), incMono, int32(limit), int32(offset))
	if err != nil {
		s.handleServiceError(w, r, err)
		return
	}
	writeCacheableJSON(w, r, http.StatusOK, page.DatasetVersion, page)
}

func (s *Server) handleGetSubstance(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeProblem(w, r, http.StatusBadRequest, "invalid-uuid", "Invalid Substance ID", "The path parameter 'id' must be a valid UUID.")
		return
	}
	detail, err := s.svc.GetSubstanceByID(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, r, err)
		return
	}
	writeCacheableJSON(w, r, http.StatusOK, detail.DatasetVersion, detail)
}

func (s *Server) handleResolveCodes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Codes []app.CodeInput `json:"codes"`
	}
	if err := decodeStrictJSON(w, r, 1<<20, &req); err != nil {
		writeProblem(w, r, http.StatusBadRequest, "malformed-json", "Invalid Request Body", err.Error())
		return
	}
	res, err := s.svc.ResolveCodes(r.Context(), req.Codes)
	if err != nil {
		s.handleServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res.DatasetVersion, res)
}

func (s *Server) handleCalculateMetrics(w http.ResponseWriter, r *http.Request) {
	var in metrics.PatientInput
	if err := decodeStrictJSON(w, r, 64<<10, &in); err != nil {
		writeProblem(w, r, http.StatusBadRequest, "malformed-json", "Invalid Request Body", err.Error())
		return
	}
	out, err := metrics.Calculate(in)
	if err != nil {
		writeProblem(w, r, http.StatusUnprocessableEntity, "invalid-clinical-parameter", "Invalid Clinical Parameter", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, "", map[string]any{
		"patient_metrics": out,
		"disclaimer":      app.ClinicalDisclaimer,
	})
}

func (s *Server) handleCheckInteractions(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Medications []app.CodeInput `json:"medications"`
	}
	if err := decodeStrictJSON(w, r, 1<<20, &req); err != nil {
		writeProblem(w, r, http.StatusBadRequest, "malformed-json", "Invalid Request Body", err.Error())
		return
	}
	res, err := s.svc.CheckInteractions(r.Context(), req.Medications)
	if err != nil {
		s.handleServiceError(w, r, err)
		return
	}
	for _, a := range res.Alerts {
		s.metrics.RecordCDSAlert("ddi", string(a.Severity))
	}
	writeJSON(w, http.StatusOK, res.DatasetVersion, res)
}

func (s *Server) handleEvaluateDosing(w http.ResponseWriter, r *http.Request) {
	var req app.DosingEvaluateRequest
	if err := decodeStrictJSON(w, r, 1<<20, &req); err != nil {
		writeProblem(w, r, http.StatusBadRequest, "malformed-json", "Invalid Request Body", err.Error())
		return
	}
	res, err := s.svc.EvaluateDosing(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, r, err)
		return
	}
	for _, a := range res.Alerts {
		s.metrics.RecordCDSAlert("dosing", string(a.Severity))
	}
	writeJSON(w, http.StatusOK, res.DatasetVersion, res)
}

func (s *Server) handleCheckAllergies(w http.ResponseWriter, r *http.Request) {
	var req app.AllergyCheckRequest
	if err := decodeStrictJSON(w, r, 1<<20, &req); err != nil {
		writeProblem(w, r, http.StatusBadRequest, "malformed-json", "Invalid Request Body", err.Error())
		return
	}
	res, err := s.svc.CheckAllergies(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, r, err)
		return
	}
	for _, a := range res.Alerts {
		s.metrics.RecordCDSAlert("allergy", string(a.Severity))
	}
	writeJSON(w, http.StatusOK, res.DatasetVersion, res)
}

func (s *Server) handleCheckPGx(w http.ResponseWriter, r *http.Request) {
	var req app.PGxCheckRequest
	if err := decodeStrictJSON(w, r, 1<<20, &req); err != nil {
		writeProblem(w, r, http.StatusBadRequest, "malformed-json", "Invalid Request Body", err.Error())
		return
	}
	res, err := s.svc.CheckPGx(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, r, err)
		return
	}
	for _, a := range res.Alerts {
		s.metrics.RecordCDSAlert("pgx", string(a.Severity))
	}
	writeJSON(w, http.StatusOK, res.DatasetVersion, res)
}

// handleCheckDuplications screens a regimen for exact active-ingredient and therapeutic-class duplication.
func (s *Server) handleCheckDuplications(w http.ResponseWriter, r *http.Request) {
	var req app.DuplicationCheckRequest
	if err := decodeStrictJSON(w, r, 1<<20, &req); err != nil {
		writeProblem(w, r, http.StatusBadRequest, "malformed-json", "Invalid Request Body", err.Error())
		return
	}
	res, err := s.svc.CheckDuplications(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, r, err)
		return
	}
	for _, a := range res.Alerts {
		s.metrics.RecordCDSAlert("duplication", string(a.Severity))
	}
	writeJSON(w, http.StatusOK, res.DatasetVersion, res)
}

func (s *Server) handleReviewRegimen(w http.ResponseWriter, r *http.Request) {
	var req app.RegimenReviewRequest
	if err := decodeStrictJSON(w, r, 1<<20, &req); err != nil {
		writeProblem(w, r, http.StatusBadRequest, "malformed-json", "Invalid Request Body", err.Error())
		return
	}
	res, err := s.svc.ReviewRegimen(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, r, err)
		return
	}
	for _, a := range res.Interactions {
		s.metrics.RecordCDSAlert("ddi", string(a.Severity))
	}
	for _, a := range res.DosingAlerts {
		s.metrics.RecordCDSAlert("dosing", string(a.Severity))
	}
	for _, a := range res.AllergyAlerts {
		s.metrics.RecordCDSAlert("allergy", string(a.Severity))
	}
	for _, a := range res.PGxAlerts {
		s.metrics.RecordCDSAlert("pgx", string(a.Severity))
	}
	for _, a := range res.DuplicationAlerts {
		s.metrics.RecordCDSAlert("duplication", string(a.Severity))
	}
	writeJSON(w, http.StatusOK, res.DatasetVersion, res)
}

func (s *Server) handleGetFHIRMedicationKnowledge(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		fhir.WriteOperationOutcome(w, http.StatusBadRequest, "invalid", "Path parameter 'id' must be a valid UUID.")
		return
	}
	detail, err := s.svc.GetDrugByID(r.Context(), id, app.DrugLookupOptions{
		IncludeIngredients: true,
		IncludeProducts:    true,
		IncludeMonograph:   false,
		CountryCode:        r.URL.Query().Get("country"),
		ProductsLimit:      25,
	})
	if err != nil {
		if errors.Is(err, app.ErrNotFound) {
			fhir.WriteOperationOutcome(w, http.StatusNotFound, "not-found", "MedicationKnowledge resource not found in active dataset.")
			return
		}
		if errors.Is(err, app.ErrNoActiveDataset) {
			fhir.WriteOperationOutcome(w, http.StatusServiceUnavailable, "transient", "No active dataset snapshot is currently published.")
			return
		}
		s.logger.Error("fhir_lookup_failed", "request_id", middleware.GetReqID(r.Context()), "error", err)
		fhir.WriteOperationOutcome(w, http.StatusInternalServerError, "exception", "An unexpected error occurred.")
		return
	}

	mk := fhir.BuildMedicationKnowledge(detail)
	writeCacheableTypedJSON(w, r, http.StatusOK, fhir.ContentTypeFHIR, detail.DatasetVersion, mk)
}

func (s *Server) handleServiceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, app.ErrNotFound):
		writeProblem(w, r, http.StatusNotFound, "not-found", "Resource Not Found", "The requested clinical resource does not exist in the active dataset.")
	case errors.Is(err, app.ErrInvalidInput):
		writeProblem(w, r, http.StatusUnprocessableEntity, "invalid-input", "Validation Failed", err.Error())
	case errors.Is(err, app.ErrNoActiveDataset):
		writeProblem(w, r, http.StatusServiceUnavailable, "dataset-not-published", "No Active Dataset", "No clinical dataset snapshot is currently active.")
	default:
		s.logger.Error("internal_error", "request_id", middleware.GetReqID(r.Context()), "error", err)
		writeProblem(w, r, http.StatusInternalServerError, "internal-error", "Internal Server Error", "An unexpected error occurred.")
	}
}

func parseIncludes(raw string) map[string]bool {
	out := map[string]bool{}
	for part := range strings.SplitSeq(raw, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p != "" {
			out[p] = true
		}
	}
	return out
}
