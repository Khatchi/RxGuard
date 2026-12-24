import http from 'k6/http';
import { check, sleep } from 'k6';
import { Trend } from 'k6/metrics';

const searchLatency = new Trend('rxguard_search_ms');
const rxcuiLatency = new Trend('rxguard_rxcui_ms');
const reviewLatency = new Trend('rxguard_regimen_review_ms');

export const options = {
  stages: [
    { duration: '10s', target: 10 },
    { duration: '20s', target: 25 },
    { duration: '10s', target: 0 },
  ],
  thresholds: {
    http_req_failed: ['rate<0.01'],
    rxguard_search_ms: ['p(95)<50'],
    rxguard_rxcui_ms: ['p(95)<50'],
    rxguard_regimen_review_ms: ['p(95)<100'],
  },
};

const BASE_URL = __ENV.BASE_URL || 'http://localhost:8080';
const API_KEY = __ENV.API_KEY || '';

const headers = {
  'Content-Type': 'application/json',
  'X-API-Key': API_KEY,
};

const regimenPayload = JSON.stringify({
  medications: [
    { system: 'DIN', code: '02238682' },
    { system: 'RXNORM', code: '198051' },
    { system: 'RXNORM', code: '860975', dose: { value: '1000', ucum: 'mg', frequency: 'BID' } },
    { system: 'RXNORM', code: '1665093' },
  ],
  allergies: [{ system: 'UNII', code: '804826J2HU', reaction_type: 'ige_anaphylaxis' }],
  genotypes: [{ gene: 'CYP2C19', phenotype: 'PM' }],
  patient: {
    age_years: 68,
    sex: 'female',
    weight_kg: '92.0',
    height_cm: '162.0',
    serum_creatinine_mg_dl: '1.6',
  },
});

export default function () {
  const sRes = http.get(`${BASE_URL}/v1/drugs/search?q=atorvastatin`, { headers });
  searchLatency.add(sRes.timings.duration);
  check(sRes, { 'search 200': (r) => r.status === 200 });

  const rxRes = http.get(`${BASE_URL}/v1/drugs/rxcui/860975?include=ingredients,products`, { headers });
  rxcuiLatency.add(rxRes.timings.duration);
  check(rxRes, { 'rxcui 200': (r) => r.status === 200 });

  const rRes = http.post(`${BASE_URL}/v1/cds/regimen-review`, regimenPayload, { headers });
  reviewLatency.add(rRes.timings.duration);
  check(rRes, {
    'regimen-review 200': (r) => r.status === 200,
    'highest_severity contraindicated': (r) => r.json('summary.highest_severity') === 'contraindicated',
  });

  sleep(0.1);
}
