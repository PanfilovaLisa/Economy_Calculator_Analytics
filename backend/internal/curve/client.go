package curve

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

var defaultHTTPClient = &http.Client{
	Timeout: 180 * time.Second,
}

type Client struct {
	Scenario string
	Points   []Point
}

func (c *Client) GetScenarioName() string {
	return c.Scenario
}

func (c *Client) GetDiscountFactor(targetTenor float64) (float64, error) {
	n := len(c.Points)
	if n == 0 {
		return 0, fmt.Errorf("empty curve")
	}

	if targetTenor <= c.Points[0].Tenor {
		return c.Points[0].DiscountFactor, nil
	}

	last := c.Points[n-1]
	if targetTenor >= last.Tenor {
		return last.DiscountFactor, nil
	}

	i := sort.Search(n, func(i int) bool {
		return c.Points[i].Tenor >= targetTenor
	})
	if i == 0 {
		return c.Points[0].DiscountFactor, nil
	}

	p1 := c.Points[i-1]
	p2 := c.Points[i]
	if p2.Tenor == p1.Tenor {
		return p1.DiscountFactor, nil
	}

	slope := (p2.DiscountFactor - p1.DiscountFactor) / (p2.Tenor - p1.Tenor)
	return p1.DiscountFactor + (targetTenor-p1.Tenor)*slope, nil
}

type CurveNotAvailableError struct {
	Date         string
	MissingDates []string
	Reason       string
}

func (e *CurveNotAvailableError) Error() string {
	if len(e.MissingDates) > 0 {
		return fmt.Sprintf("curve for date %s is not available: missing_dates=%v", e.Date, e.MissingDates)
	}
	return fmt.Sprintf("curve for date %s is not available: %s", e.Date, e.Reason)
}

type PortfolioCurves struct {
	Curves          map[string]*Client
	ScenarioVersion *string
}

// за один HTTP-запрос загружает все сценарии кривых на указанную дату (YYYY-MM-DD)
func FetchAllCurves(ctx context.Context, baseURL, date string) (PortfolioCurves, error) {
	url := fmt.Sprintf("%s/curves/processed?date=%s", strings.TrimRight(baseURL, "/"), date)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return PortfolioCurves{}, &CurveNotAvailableError{Date: date, Reason: err.Error()}
	}

	resp, err := defaultHTTPClient.Do(req)
	if err != nil {
		return PortfolioCurves{}, &CurveNotAvailableError{Date: date, Reason: err.Error()}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return PortfolioCurves{}, &CurveNotAvailableError{
			Date:   date,
			Reason: fmt.Sprintf("yield curves service returned status %d", resp.StatusCode),
		}
	}

	var apiResp APIResponse
	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		return PortfolioCurves{}, fmt.Errorf("json decode failed: %w", err)
	}

	if len(apiResp.Missing) > 0 || len(apiResp.Snapshots) == 0 {
		return PortfolioCurves{}, &CurveNotAvailableError{
			Date:         date,
			MissingDates: apiResp.Missing,
			Reason:       "no snapshots found",
		}
	}

	snapshot := apiResp.Snapshots[len(apiResp.Snapshots)-1]
	res := PortfolioCurves{
		Curves: make(map[string]*Client, len(snapshot.Curves)),
	}

	for _, c := range snapshot.Curves {
		if res.ScenarioVersion == nil && c.ScenarioVersion != nil {
			res.ScenarioVersion = c.ScenarioVersion
		}
		pts := make([]Point, len(c.Points))
		copy(pts, c.Points)
		sort.Slice(pts, func(i, j int) bool {
			return pts[i].Tenor < pts[j].Tenor
		})
		res.Curves[c.Scenario] = &Client{
			Scenario: c.Scenario,
			Points:   pts,
		}
	}

	return res, nil
}
