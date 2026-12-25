package rxguard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client is a zero-dependency Go HTTP client for the RxGuard Drug Knowledge & CDS API.
type Client struct {
	baseURL    string
	apiKey     string
	userAgent  string
	httpClient *http.Client
}

// Option customizes a Client created via NewClient.
type Option func(*Client)

// WithHTTPClient overrides the underlying *http.Client used for API requests.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

// WithTimeout configures the HTTP request timeout on the default client.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) {
		if d > 0 && c.httpClient != nil {
			c.httpClient.Timeout = d
		}
	}
}

// WithUserAgent sets a custom User-Agent header sent with every request.
func WithUserAgent(ua string) Option {
	return func(c *Client) {
		if trimmed := strings.TrimSpace(ua); trimmed != "" {
			c.userAgent = trimmed
		}
	}
}

// NewClient creates a validated RxGuard API client for baseURL and optional apiKey.
func NewClient(baseURL, apiKey string, opts ...Option) (*Client, error) {
	raw := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if raw == "" {
		return nil, errors.New("baseURL is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid baseURL %q: must be an http or https URL", baseURL)
	}

	c := &Client{
		baseURL:    raw,
		apiKey:     strings.TrimSpace(apiKey),
		userAgent:  "rxguard-go-sdk",
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c, nil
}

// Health calls GET /healthz.
func (c *Client) Health(ctx context.Context) (*HealthStatus, error) {
	var out HealthStatus
	if err := c.doJSON(ctx, http.MethodGet, "/healthz", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Ready calls GET /readyz.
func (c *Client) Ready(ctx context.Context) (*ReadinessStatus, error) {
	var out ReadinessStatus
	if err := c.doJSON(ctx, http.MethodGet, "/readyz", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CurrentDataset calls GET /v1/datasets/current.
func (c *Client) CurrentDataset(ctx context.Context) (*DatasetInfo, error) {
	var out DatasetInfo
	if err := c.doJSON(ctx, http.MethodGet, "/v1/datasets/current", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SearchDrugs calls GET /v1/drugs/search with optional query filters.
func (c *Client) SearchDrugs(ctx context.Context, opts SearchOptions) (*SearchResult, error) {
	q := url.Values{}
	if opts.Query != "" {
		q.Set("q", opts.Query)
	}
	if opts.Route != "" {
		q.Set("route", opts.Route)
	}
	if opts.CountryCode != "" {
		q.Set("country", opts.CountryCode)
	}
	if opts.ATCPrefix != "" {
		q.Set("atc", opts.ATCPrefix)
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Offset > 0 {
		q.Set("offset", strconv.Itoa(opts.Offset))
	}

	path := "/v1/drugs/search"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out SearchResult
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetDrug calls GET /v1/drugs/{id}.
func (c *Client) GetDrug(ctx context.Context, id string, opts DrugLookupOptions) (*DrugDetail, error) {
	path := "/v1/drugs/" + url.PathEscape(strings.TrimSpace(id)) + encodeDrugLookupQuery(opts)
	var out DrugDetail
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetDrugByRxCUI calls GET /v1/drugs/rxcui/{rxcui}.
func (c *Client) GetDrugByRxCUI(ctx context.Context, rxcui string, opts DrugLookupOptions) (*DrugDetail, error) {
	path := "/v1/drugs/rxcui/" + url.PathEscape(strings.TrimSpace(rxcui)) + encodeDrugLookupQuery(opts)
	var out DrugDetail
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListDrugProducts calls GET /v1/drugs/{id}/products.
func (c *Client) ListDrugProducts(ctx context.Context, id string, opts ProductsOptions) (*DrugProductsPage, error) {
	q := url.Values{}
	if opts.CountryCode != "" {
		q.Set("country", opts.CountryCode)
	}
	if opts.IncludeMonograph {
		q.Set("include", "monograph")
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Offset > 0 {
		q.Set("offset", strconv.Itoa(opts.Offset))
	}

	path := "/v1/drugs/" + url.PathEscape(strings.TrimSpace(id)) + "/products"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out DrugProductsPage
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetSubstance calls GET /v1/substances/{id}.
func (c *Client) GetSubstance(ctx context.Context, id string) (*SubstanceDetail, error) {
	path := "/v1/substances/" + url.PathEscape(strings.TrimSpace(id))
	var out SubstanceDetail
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetFHIRMedicationKnowledge calls GET /fhir/r4/MedicationKnowledge/{id} and returns raw FHIR R4 JSON.
func (c *Client) GetFHIRMedicationKnowledge(ctx context.Context, id, countryCode string) (json.RawMessage, error) {
	path := "/fhir/r4/MedicationKnowledge/" + url.PathEscape(strings.TrimSpace(id))
	if cc := strings.TrimSpace(countryCode); cc != "" {
		path += "?country=" + url.QueryEscape(cc)
	}
	var out json.RawMessage
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ResolveCodes calls POST /v1/codes/resolve.
func (c *Client) ResolveCodes(ctx context.Context, codes []CodeInput) (*ResolveResult, error) {
	var out ResolveResult
	if err := c.doJSON(ctx, http.MethodPost, "/v1/codes/resolve", map[string]any{"codes": codes}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CalculateMetrics calls POST /v1/cds/metrics/calculate.
func (c *Client) CalculateMetrics(ctx context.Context, patient PatientInput) (*MetricsResponse, error) {
	var out MetricsResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/cds/metrics/calculate", patient, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CheckInteractions calls POST /v1/cds/interactions/check.
func (c *Client) CheckInteractions(ctx context.Context, meds []CodeInput) (*InteractionsResponse, error) {
	var out InteractionsResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/cds/interactions/check", map[string]any{"medications": meds}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// EvaluateDosing calls POST /v1/cds/dosing/evaluate.
func (c *Client) EvaluateDosing(ctx context.Context, req DosingEvaluateRequest) (*DosingEvaluateResponse, error) {
	var out DosingEvaluateResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/cds/dosing/evaluate", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CheckAllergies calls POST /v1/cds/allergies/check.
func (c *Client) CheckAllergies(ctx context.Context, req AllergyCheckRequest) (*AllergyCheckResponse, error) {
	var out AllergyCheckResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/cds/allergies/check", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CheckPGx calls POST /v1/cds/pgx/check.
func (c *Client) CheckPGx(ctx context.Context, req PGxCheckRequest) (*PGxCheckResponse, error) {
	var out PGxCheckResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/cds/pgx/check", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CheckDuplications calls POST /v1/cds/duplications/check.
func (c *Client) CheckDuplications(ctx context.Context, req DuplicationCheckRequest) (*DuplicationCheckResponse, error) {
	var out DuplicationCheckResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/cds/duplications/check", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ReviewRegimen calls POST /v1/cds/regimen-review.
func (c *Client) ReviewRegimen(ctx context.Context, req RegimenReviewRequest) (*RegimenReviewResponse, error) {
	var out RegimenReviewResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/cds/regimen-review", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func encodeDrugLookupQuery(opts DrugLookupOptions) string {
	q := url.Values{}
	var includes []string
	if opts.IncludeIngredients {
		includes = append(includes, "ingredients")
	}
	if opts.IncludeProducts {
		includes = append(includes, "products")
	}
	if opts.IncludeMonograph {
		includes = append(includes, "monograph")
	}
	if len(includes) > 0 {
		q.Set("include", strings.Join(includes, ","))
	}
	if opts.CountryCode != "" {
		q.Set("country", opts.CountryCode)
	}
	if opts.ProductsLimit > 0 {
		q.Set("products_limit", strconv.Itoa(opts.ProductsLimit))
	}
	if encoded := q.Encode(); encoded != "" {
		return "?" + encoded
	}
	return ""
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, dst any) error {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/json, application/fhir+json")
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	if c.apiKey != "" {
		req.Header.Set("X-API-Key", c.apiKey)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("http %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return fmt.Errorf("read response %s %s: %w", method, path, err)
	}

	if resp.StatusCode >= 400 {
		return parseAPIError(resp, respBytes)
	}
	if dst == nil || len(respBytes) == 0 {
		return nil
	}
	if err := json.Unmarshal(respBytes, dst); err != nil {
		return fmt.Errorf("decode response %s %s: %w", method, path, err)
	}
	return nil
}

func parseAPIError(resp *http.Response, body []byte) error {
	apiErr := &APIError{
		StatusCode:     resp.StatusCode,
		DatasetVersion: resp.Header.Get("X-Dataset-Version"),
	}
	if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
		if secs, err := strconv.Atoi(ra); err == nil {
			apiErr.RetryAfter = secs
		}
	}
	_ = json.Unmarshal(body, apiErr)
	apiErr.StatusCode = resp.StatusCode
	if apiErr.Detail == "" && len(body) > 0 {
		apiErr.Detail = strings.TrimSpace(string(body))
	}
	return apiErr
}
