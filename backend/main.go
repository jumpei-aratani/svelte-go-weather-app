package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"
)

type MessageResponse struct {
	Message   string `json:"message"`
	Timestamp string `json:"timestamp"`
}

// Open-Meteoのレスポンス（今回使う範囲だけ）
type openMeteoResponse struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Timezone  string  `json:"timezone"`

	Current struct {
		Time               string  `json:"time"`
		Temperature2m      float64 `json:"temperature_2m"`
		ApparentTemp2m     float64 `json:"apparent_temperature"`
		RelativeHumidity2m float64 `json:"relative_humidity_2m"`
		Precipitation      float64 `json:"precipitation"`
		WeatherCode        int     `json:"weather_code"`
		WindSpeed10m       float64 `json:"wind_speed_10m"`
	} `json:"current"`

	Daily struct {
		Time                   []string  `json:"time"`
		WeatherCode            []int     `json:"weather_code"`
		Temperature2mMax       []float64 `json:"temperature_2m_max"`
		Temperature2mMin       []float64 `json:"temperature_2m_min"`
		PrecipitationProbMax   []float64 `json:"precipitation_probability_max"`
		PrecipitationSum       []float64 `json:"precipitation_sum"`
		WindSpeed10mMax        []float64 `json:"wind_speed_10m_max"`
		ApparentTemperatureMax []float64 `json:"apparent_temperature_max"`
		ApparentTemperatureMin []float64 `json:"apparent_temperature_min"`
	} `json:"daily"`
}

// フロントに返す整形済みレスポンス
type WeatherOut struct {
	Location struct {
		Lat      float64 `json:"lat"`
		Lon      float64 `json:"lon"`
		Timezone string  `json:"timezone"`
	} `json:"location"`
	Current struct {
		Time        string  `json:"time"`
		TempC       float64 `json:"tempC"`
		FeelsLikeC  float64 `json:"feelsLikeC"`
		HumidityPct float64 `json:"humidityPct"`
		WindMS      float64 `json:"windMS"`
		PrecipMM    float64 `json:"precipMM"`
		Code        int     `json:"code"`
		Summary     string  `json:"summary"`
	} `json:"current"`
	Daily []struct {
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
	} `json:"daily"`
}

// ---- 超簡易キャッシュ（DBなしでも速度＆API節約できる） ----
type cacheItem struct {
	payload []byte
	expires time.Time
}

type memoryCache struct {
	mu    sync.RWMutex
	items map[string]cacheItem
	ttl   time.Duration
}

func newMemoryCache(ttl time.Duration) *memoryCache {
	return &memoryCache{
		items: map[string]cacheItem{},
		ttl:   ttl,
	}
}

func (c *memoryCache) get(key string) ([]byte, bool) {
	c.mu.RLock()
	it, ok := c.items[key]
	c.mu.RUnlock()
	if !ok || time.Now().After(it.expires) {
		return nil, false
	}
	return it.payload, true
}

func (c *memoryCache) set(key string, payload []byte) {
	c.mu.Lock()
	c.items[key] = cacheItem{payload: payload, expires: time.Now().Add(c.ttl)}
	c.mu.Unlock()
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	cache := newMemoryCache(10 * time.Minute)

	mux := http.NewServeMux()

	// ヘルスチェック
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// サンプル
	mux.HandleFunc("/api/message", func(w http.ResponseWriter, r *http.Request) {
		resp := MessageResponse{
			Message:   "Hello from Go backend!",
			Timestamp: time.Now().Format(time.RFC3339),
		}
		writeJSON(w, http.StatusOK, resp)
	})

	// 天気（現在＋7日）
	mux.HandleFunc("/api/weather", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		lat, lon, err := parseLatLon(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}

		// キャッシュキー：小数第2位で丸め（ガバっと同一地点扱い）
		key := fmt.Sprintf("%.2f,%.2f", round(lat, 2), round(lon, 2))
		if payload, ok := cache.get(key); ok {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
			return
		}

		out, err := fetchAndTransformOpenMeteo(lat, lon)
		if err != nil {
			log.Printf("weather fetch error: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to fetch weather"})
			return
		}

		payload, _ := json.Marshal(out)
		cache.set(key, payload)

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	})

	handler := withCORS(mux)
	addr := ":" + port
	log.Printf("Go backend listening on http://localhost%s", addr)
	log.Fatal(http.ListenAndServe(addr, handler))
}

func parseLatLon(r *http.Request) (float64, float64, error) {
	q := r.URL.Query()
	latStr := q.Get("lat")
	lonStr := q.Get("lon")
	if latStr == "" || lonStr == "" {
		return 0, 0, errors.New("lat and lon are required")
	}
	lat, err := strconv.ParseFloat(latStr, 64)
	if err != nil || math.IsNaN(lat) || math.IsInf(lat, 0) {
		return 0, 0, errors.New("invalid lat")
	}
	lon, err := strconv.ParseFloat(lonStr, 64)
	if err != nil || math.IsNaN(lon) || math.IsInf(lon, 0) {
		return 0, 0, errors.New("invalid lon")
	}
	if lat < -90 || lat > 90 {
		return 0, 0, errors.New("lat out of range")
	}
	if lon < -180 || lon > 180 {
		return 0, 0, errors.New("lon out of range")
	}
	return lat, lon, nil
}

func fetchAndTransformOpenMeteo(lat, lon float64) (*WeatherOut, error) {
	// Open-Meteo Forecast API（キー不要）
	// current/daily のパラメータは公式ドキュメントに沿う :contentReference[oaicite:1]{index=1}
	u, _ := url.Parse("https://api.open-meteo.com/v1/forecast")
	q := u.Query()
	q.Set("latitude", fmt.Sprintf("%f", lat))
	q.Set("longitude", fmt.Sprintf("%f", lon))
	q.Set("timezone", "Asia/Tokyo")
	q.Set("forecast_days", "7")

	// 現在
	q.Set("current", "temperature_2m,apparent_temperature,relative_humidity_2m,precipitation,weather_code,wind_speed_10m")

	// 日次（7日分）
	q.Set("daily", "weather_code,temperature_2m_max,temperature_2m_min,apparent_temperature_max,apparent_temperature_min,precipitation_probability_max,precipitation_sum,wind_speed_10m_max")

	u.RawQuery = q.Encode()

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(u.String())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("open-meteo bad status: %d body=%s", resp.StatusCode, string(b))
	}

	var om openMeteoResponse
	if err := json.NewDecoder(resp.Body).Decode(&om); err != nil {
		return nil, err
	}

	out := &WeatherOut{}
	out.Location.Lat = om.Latitude
	out.Location.Lon = om.Longitude
	out.Location.Timezone = om.Timezone

	out.Current.Time = om.Current.Time
	out.Current.TempC = om.Current.Temperature2m
	out.Current.FeelsLikeC = om.Current.ApparentTemp2m
	out.Current.HumidityPct = om.Current.RelativeHumidity2m
	out.Current.WindMS = kmhToMS(om.Current.WindSpeed10m)
	out.Current.PrecipMM = om.Current.Precipitation
	out.Current.Code = om.Current.WeatherCode
	out.Current.Summary = weatherSummary(om.Current.WeatherCode)

	n := minLen(
		len(om.Daily.Time),
		len(om.Daily.WeatherCode),
		len(om.Daily.Temperature2mMax),
		len(om.Daily.Temperature2mMin),
		len(om.Daily.PrecipitationProbMax),
		len(om.Daily.PrecipitationSum),
		len(om.Daily.WindSpeed10mMax),
		len(om.Daily.ApparentTemperatureMax),
		len(om.Daily.ApparentTemperatureMin),
	)

	out.Daily = make([]struct {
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
	}, 0, n)

	for i := 0; i < n; i++ {
		out.Daily = append(out.Daily, struct {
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
			Date:             om.Daily.Time[i],
			Code:             om.Daily.WeatherCode[i],
			Summary:          weatherSummary(om.Daily.WeatherCode[i]),
			MaxC:             om.Daily.Temperature2mMax[i],
			MinC:             om.Daily.Temperature2mMin[i],
			FeelsMaxC:        om.Daily.ApparentTemperatureMax[i],
			FeelsMinC:        om.Daily.ApparentTemperatureMin[i],
			PrecipProbMaxPct: om.Daily.PrecipitationProbMax[i],
			PrecipSumMM:      om.Daily.PrecipitationSum[i],
			WindMaxMS:        kmhToMS(om.Daily.WindSpeed10mMax[i]),
		})
	}

	return out, nil
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 開発用：SvelteKit dev server
		w.Header().Set("Access-Control-Allow-Origin", "http://localhost:5173")
		w.Header().Set("Access-Control-Allow-Methods", "GET,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type,Authorization")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func round(x float64, digits int) float64 {
	pow := math.Pow(10, float64(digits))
	return math.Round(x*pow) / pow
}

func kmhToMS(kmh float64) float64 {
	return kmh / 3.6
}

func minLen(ns ...int) int {
	if len(ns) == 0 {
		return 0
	}
	m := ns[0]
	for _, n := range ns[1:] {
		if n < m {
			m = n
		}
	}
	return m
}

// Open-Meteo の weather_code は WMO の解釈コードに基づく :contentReference[oaicite:2]{index=2}
// ここでは“よく使う範囲”だけ人間向けにざっくり表示（必要なら拡張OK）
func weatherSummary(code int) string {
	switch code {
	case 0:
		return "快晴"
	case 1, 2, 3:
		return "晴れ〜くもり"
	case 45, 48:
		return "霧"
	case 51, 53, 55:
		return "霧雨"
	case 61, 63, 65:
		return "雨"
	case 66, 67:
		return "凍雨"
	case 71, 73, 75:
		return "雪"
	case 80, 81, 82:
		return "にわか雨"
	case 95:
		return "雷雨"
	case 96, 99:
		return "雷雨（ひょう）"
	default:
		return "不明"
	}
}

type weatherFetcher func(lat, lon float64) (*WeatherOut, error)

func newMux(cache *memoryCache, fetch weatherFetcher) http.Handler {
	mux := http.NewServeMux()

	// ヘルスチェック
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// サンプルAPI
	mux.HandleFunc("/api/message", func(w http.ResponseWriter, r *http.Request) {
		resp := MessageResponse{
			Message:   "Hello from Go backend!",
			Timestamp: time.Now().Format(time.RFC3339),
		}
		writeJSON(w, http.StatusOK, resp)
	})

	// 天気（現在＋7日）
	mux.HandleFunc("/api/weather", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		lat, lon, err := parseLatLon(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}

		key := fmt.Sprintf("%.2f,%.2f", round(lat, 2), round(lon, 2))

		if payload, ok := cache.get(key); ok {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
			return
		}

		out, err := fetch(lat, lon)
		if err != nil {
			log.Printf("weather fetch error: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to fetch weather"})
			return
		}

		payload, _ := json.Marshal(out)
		cache.set(key, payload)

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	})

	return mux
}
