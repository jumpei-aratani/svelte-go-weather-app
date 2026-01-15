package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestWeatherSummary(t *testing.T) {
	cases := []struct {
		code int
		want string
	}{
		{0, "快晴"},
		{1, "晴れ〜くもり"},
		{2, "晴れ〜くもり"},
		{3, "晴れ〜くもり"},
		{45, "霧"},
		{61, "雨"},
		{71, "雪"},
		{95, "雷雨"},
		{999, "不明"},
	}

	for _, c := range cases {
		got := weatherSummary(c.code)
		if got != c.want {
			t.Fatalf("code=%d got=%q want=%q", c.code, got, c.want)
		}
	}
}

func TestParseLatLon(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/weather", nil)
	_, _, err := parseLatLon(req)
	if err == nil {
		t.Fatalf("expected error for missing query params")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/weather?lat=abc&lon=135", nil)
	_, _, err = parseLatLon(req)
	if err == nil {
		t.Fatalf("expected error for invalid lat")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/weather?lat=35&lon=xyz", nil)
	_, _, err = parseLatLon(req)
	if err == nil {
		t.Fatalf("expected error for invalid lon")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/weather?lat=95&lon=135", nil)
	_, _, err = parseLatLon(req)
	if err == nil {
		t.Fatalf("expected error for lat out of range")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/weather?lat=35&lon=190", nil)
	_, _, err = parseLatLon(req)
	if err == nil {
		t.Fatalf("expected error for lon out of range")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/weather?lat=35&lon=135", nil)
	lat, lon, err := parseLatLon(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if lat != 35 || lon != 135 {
		t.Fatalf("got lat=%v lon=%v", lat, lon)
	}
}

func TestHealthEndpoint(t *testing.T) {
	cache := newMemoryCache(10 * time.Minute)
	mux := newMux(cache, func(lat, lon float64) (*WeatherOut, error) {
		return &WeatherOut{}, nil
	})

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rr := httptest.NewRecorder()

	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status got=%d want=%d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}

	var got map[string]string
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("invalid json: %v body=%s", err, rr.Body.String())
	}
	if got["status"] != "ok" {
		t.Fatalf("status field got=%q want=%q", got["status"], "ok")
	}
}

func TestWeatherEndpoint_UsesFetcherAndReturnsJSON(t *testing.T) {
	cache := newMemoryCache(10 * time.Minute)

	fetcher := func(lat, lon float64) (*WeatherOut, error) {
		out := &WeatherOut{}
		out.Location.Lat = lat
		out.Location.Lon = lon
		out.Location.Timezone = "Asia/Tokyo"
		out.Current.Time = "2026-01-09T00:00:00+09:00"
		out.Current.TempC = 10.5
		out.Current.FeelsLikeC = 9.9
		out.Current.HumidityPct = 40
		out.Current.WindMS = 3.2
		out.Current.PrecipMM = 0
		out.Current.Code = 1
		out.Current.Summary = "晴れ〜くもり"
		out.Daily = []struct {
			Date             string  `json:"date"`
			Code             int     `json:"code"`
			Summary          string  `json:"summary"`
			MaxC             float64 `json:"maxC"`
			MinC             float64 `json:"minC"`
			FeelsMaxC        float64 `json:"feelsMaxC"`
			FeelsMinC        float64 `json:"feelsMinC"`
			PrecipProbMaxPct float64 `json:"precipProbMaxPct"`
			PrecipSumMM      float64 `json:"precipSumMM"`
			WindMaxMS        float64 `json:"windMaxMS"`
		}{
			{
				Date:             "2026-01-09",
				Code:             1,
				Summary:          "晴れ〜くもり",
				MaxC:             12,
				MinC:             6,
				FeelsMaxC:        11,
				FeelsMinC:        5,
				PrecipProbMaxPct: 10,
				PrecipSumMM:      0,
				WindMaxMS:        4.0,
			},
		}
		return out, nil
	}

	mux := newMux(cache, fetcher)

	req := httptest.NewRequest(http.MethodGet, "/api/weather?lat=35&lon=135", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status got=%d want=%d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); ct == "" {
		t.Fatalf("expected content-type header")
	}

	var got WeatherOut
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("invalid json: %v body=%s", err, rr.Body.String())
	}
	if got.Location.Timezone != "Asia/Tokyo" {
		t.Fatalf("timezone got=%q", got.Location.Timezone)
	}
	if got.Current.Summary != "晴れ〜くもり" {
		t.Fatalf("summary got=%q", got.Current.Summary)
	}
	if len(got.Daily) != 1 {
		t.Fatalf("daily length got=%d want=1", len(got.Daily))
	}
}

func TestWeatherEndpoint_CacheWorks(t *testing.T) {
	cache := newMemoryCache(10 * time.Minute)

	var calls int32
	fetcher := func(lat, lon float64) (*WeatherOut, error) {
		atomic.AddInt32(&calls, 1)
		out := &WeatherOut{}
		out.Location.Lat = lat
		out.Location.Lon = lon
		out.Location.Timezone = "Asia/Tokyo"
		out.Current.Time = "2026-01-09T00:00:00+09:00"
		out.Current.TempC = 10
		out.Current.Summary = "快晴"
		return out, nil
	}

	mux := newMux(cache, fetcher)

	// 35.0001 と 35.0002 は丸め(小数2桁)で同じキーになりやすい → キャッシュ確認しやすい
	req1 := httptest.NewRequest(http.MethodGet, "/api/weather?lat=35.0001&lon=135.0001", nil)
	rr1 := httptest.NewRecorder()
	mux.ServeHTTP(rr1, req1)

	req2 := httptest.NewRequest(http.MethodGet, "/api/weather?lat=35.0002&lon=135.0002", nil)
	rr2 := httptest.NewRecorder()
	mux.ServeHTTP(rr2, req2)

	if rr1.Code != http.StatusOK || rr2.Code != http.StatusOK {
		t.Fatalf("unexpected status rr1=%d rr2=%d", rr1.Code, rr2.Code)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("fetcher calls got=%d want=1 (cache should hit)", got)
	}
}

func TestWeatherEndpoint_BadRequestCases(t *testing.T) {
	cache := newMemoryCache(10 * time.Minute)
	mux := newMux(cache, func(lat, lon float64) (*WeatherOut, error) {
		return &WeatherOut{}, nil
	})

	cases := []string{
		"/api/weather",                 // missing
		"/api/weather?lat=35",          // missing lon
		"/api/weather?lon=135",         // missing lat
		"/api/weather?lat=abc&lon=135", // invalid lat
		"/api/weather?lat=35&lon=xyz",  // invalid lon
		"/api/weather?lat=95&lon=135",  // lat out of range
		"/api/weather?lat=35&lon=190",  // lon out of range
	}

	for _, path := range cases {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("path=%s status got=%d want=%d body=%s", path, rr.Code, http.StatusBadRequest, rr.Body.String())
		}
	}
}

func TestWeatherEndpoint_FetcherErrorReturns502(t *testing.T) {
	cache := newMemoryCache(10 * time.Minute)
	mux := newMux(cache, func(lat, lon float64) (*WeatherOut, error) {
		return nil, errors.New("boom")
	})

	req := httptest.NewRequest(http.MethodGet, "/api/weather?lat=35&lon=135", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadGateway {
		t.Fatalf("status got=%d want=%d body=%s", rr.Code, http.StatusBadGateway, rr.Body.String())
	}
}

func TestCORSHeaders_AreSet(t *testing.T) {
	cache := newMemoryCache(10 * time.Minute)
	mux := newMux(cache, func(lat, lon float64) (*WeatherOut, error) {
		return &WeatherOut{}, nil
	})
	handler := withCORS(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if got := rr.Header().Get("Access-Control-Allow-Origin"); got == "" {
		t.Fatalf("expected Access-Control-Allow-Origin header")
	}
}

func TestCORS_PreflightOptionsReturns204(t *testing.T) {
	cache := newMemoryCache(10 * time.Minute)
	mux := newMux(cache, func(lat, lon float64) (*WeatherOut, error) {
		return &WeatherOut{}, nil
	})
	handler := withCORS(mux)

	req := httptest.NewRequest(http.MethodOptions, "/api/weather", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("status got=%d want=%d", rr.Code, http.StatusNoContent)
	}
}
