package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const DefaultHealthCanadaDPDBaseURL = "https://health-products.canada.ca/api/drug"

type DPDClient struct {
	baseURL    string
	httpClient *http.Client
}

func NewDPDClient(baseURL string, httpClient *http.Client) *DPDClient {
	if baseURL == "" {
		baseURL = DefaultHealthCanadaDPDBaseURL
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &DPDClient{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: httpClient,
	}
}

type DPDProduct struct {
	DrugCode    int    `json:"drug_code"`
	DIN         string `json:"drug_identification_number"`
	BrandName   string `json:"brand_name"`
	CompanyName string `json:"company_name"`
	ClassName   string `json:"class_name"`
}

type DPDIngredient struct {
	IngredientName string `json:"ingredient_name"`
	Strength       string `json:"strength"`
	StrengthUnit   string `json:"strength_unit"`
}

type DPDRecord struct {
	Product     DPDProduct      `json:"product"`
	Ingredients []DPDIngredient `json:"ingredients"`
}

// FetchByDIN queries Health Canada's open Drug Product Database (DPD) REST API for a single 8-digit DIN.
func (c *DPDClient) FetchByDIN(ctx context.Context, din string) (*DPDRecord, error) {
	cleanDIN := strings.TrimSpace(din)
	if len(cleanDIN) != 8 {
		return nil, fmt.Errorf("health canada DIN must be 8 digits, got %q", din)
	}

	var products []DPDProduct
	prodURL := fmt.Sprintf("%s/drugproduct/?din=%s&lang=en&type=json", c.baseURL, url.QueryEscape(cleanDIN))
	if err := c.getJSON(ctx, prodURL, &products); err != nil {
		return nil, fmt.Errorf("fetch DPD product %s: %w", cleanDIN, err)
	}
	if len(products) == 0 {
		return nil, fmt.Errorf("no Health Canada DPD product found for DIN %s", cleanDIN)
	}

	var ingredients []DPDIngredient
	ingURL := fmt.Sprintf("%s/activeingredient/?id=%d&lang=en&type=json", c.baseURL, products[0].DrugCode)
	if err := c.getJSON(ctx, ingURL, &ingredients); err != nil {
		return nil, fmt.Errorf("fetch DPD ingredients for drug_code %d: %w", products[0].DrugCode, err)
	}

	return &DPDRecord{
		Product:     products[0],
		Ingredients: ingredients,
	}, nil
}

func (c *DPDClient) getJSON(ctx context.Context, endpoint string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "RxGuard-ETL/0.3")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d from %s", resp.StatusCode, endpoint)
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}
