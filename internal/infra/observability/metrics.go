package observability

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics holds RxGuard's isolated Prometheus registry and application collectors.
type Metrics struct {
	registry                          *prometheus.Registry
	HTTPRequestsTotal                 *prometheus.CounterVec
	HTTPRequestDuration               *prometheus.HistogramVec
	CDSAlertsTotal                    *prometheus.CounterVec
	DatasetAgeSeconds                 prometheus.Gauge
	DatasetDrugsTotal                 prometheus.Gauge
	DatasetProductsTotal              prometheus.Gauge
	DatasetScreenedSubstancesTotal    prometheus.Gauge
	DatasetCatalogOnlySubstancesTotal prometheus.Gauge
}

// NewMetrics builds a fresh isolated Prometheus registry with HTTP, CDS, and dataset freshness collectors.
func NewMetrics() *Metrics {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	m := &Metrics{
		registry: reg,
		HTTPRequestsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "rxguard_http_requests_total",
			Help: "Total HTTP requests handled by RxGuard.",
		}, []string{"method", "route", "status"}),
		HTTPRequestDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "rxguard_http_request_duration_seconds",
			Help:    "HTTP request latency distribution in seconds.",
			Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0},
		}, []string{"method", "route"}),
		CDSAlertsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "rxguard_cds_alerts_total",
			Help: "Total Clinical Decision Support alerts emitted by engine and severity.",
		}, []string{"engine", "severity"}),
		DatasetAgeSeconds: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "rxguard_dataset_age_seconds",
			Help: "Age in seconds since the active clinical dataset snapshot was published.",
		}),
		DatasetDrugsTotal: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "rxguard_dataset_drugs_total",
			Help: "Total canonical clinical drugs in the active dataset snapshot.",
		}),
		DatasetProductsTotal: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "rxguard_dataset_products_total",
			Help: "Total marketed regional products in the active dataset snapshot.",
		}),
		DatasetScreenedSubstancesTotal: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "rxguard_dataset_screened_substances_total",
			Help: "Total substances with full or partial CDS rule coverage in the active dataset snapshot.",
		}),
		DatasetCatalogOnlySubstancesTotal: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "rxguard_dataset_catalog_only_substances_total",
			Help: "Total catalog-only substances without curated CDS rules in the active dataset snapshot.",
		}),
	}

	reg.MustRegister(
		m.HTTPRequestsTotal,
		m.HTTPRequestDuration,
		m.CDSAlertsTotal,
		m.DatasetAgeSeconds,
		m.DatasetDrugsTotal,
		m.DatasetProductsTotal,
		m.DatasetScreenedSubstancesTotal,
		m.DatasetCatalogOnlySubstancesTotal,
	)
	return m
}

// Handler returns an HTTP handler exposing the isolated Prometheus registry.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// RecordCDSAlert increments the CDS alert counter for the given engine and severity.
func (m *Metrics) RecordCDSAlert(engine, severity string) {
	if m == nil {
		return
	}
	m.CDSAlertsTotal.WithLabelValues(engine, severity).Inc()
}

// RecordDatasetSnapshot updates dataset freshness and catalog coverage gauges for the active snapshot.
func (m *Metrics) RecordDatasetSnapshot(ageSeconds float64, drugs, products, screenedSubs, catalogOnlySubs int64) {
	if m == nil {
		return
	}
	if ageSeconds < 0 {
		ageSeconds = 0
	}
	m.DatasetAgeSeconds.Set(ageSeconds)
	m.DatasetDrugsTotal.Set(float64(drugs))
	m.DatasetProductsTotal.Set(float64(products))
	m.DatasetScreenedSubstancesTotal.Set(float64(screenedSubs))
	m.DatasetCatalogOnlySubstancesTotal.Set(float64(catalogOnlySubs))
}

// HTTPMiddleware records request counts and latency using chi route patterns to avoid UUID cardinality blowup.
func (m *Metrics) HTTPMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)

			route := "unmatched"
			if rctx := chi.RouteContext(r.Context()); rctx != nil && rctx.RoutePattern() != "" {
				route = rctx.RoutePattern()
			}
			status := ww.Status()
			if status == 0 {
				status = http.StatusOK
			}

			m.HTTPRequestsTotal.WithLabelValues(r.Method, route, strconv.Itoa(status)).Inc()
			m.HTTPRequestDuration.WithLabelValues(r.Method, route).Observe(time.Since(start).Seconds())
		})
	}
}
