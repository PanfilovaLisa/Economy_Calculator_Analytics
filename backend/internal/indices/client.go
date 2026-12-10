package indices

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

const defaultCBRURL = "https://www.cbr.ru/DailyInfoWebServ/DailyInfo.asmx"

type RatePoint struct {
	Date time.Time
	Rate float64 // в долях
}

type Client struct {
	baseURL    string
	httpClient *http.Client
}

func NewClient() *Client {
	return &Client{
		baseURL: defaultCBRURL,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// запрашивает историю ключевой ставки за период [from, to]
func (c *Client) FetchKeyRate(ctx context.Context, from, to time.Time) ([]RatePoint, error) {
	soapBody := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<soap:Envelope xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema" xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Body>
    <KeyRateXML xmlns="http://web.cbr.ru/">
      <fromDate>%s</fromDate>
      <ToDate>%s</ToDate>
    </KeyRateXML>
  </soap:Body>
</soap:Envelope>`, from.Format("2006-01-02T15:04:05"), to.Format("2006-01-02T15:04:05"))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL, bytes.NewBufferString(soapBody))
	if err != nil {
		return nil, fmt.Errorf("cbr: create request: %w", err)
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", "http://web.cbr.ru/KeyRateXML")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cbr: request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cbr: unexpected status %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("cbr: read body: %w", err)
	}

	return parseKeyRateXML(raw)
}

type soapEnvelope struct {
	Body struct {
		Response struct {
			Result struct {
				InnerXML string `xml:",innerxml"`
			} `xml:"KeyRateXMLResult"`
		} `xml:"KeyRateXMLResponse"`
	} `xml:"Body"`
}

type keyRateXMLDoc struct {
	XMLName xml.Name `xml:"KeyRate"`
	Items   []struct {
		DT   string  `xml:"DT"`
		Rate float64 `xml:"Rate"`
	} `xml:"KR"`
}

func parseKeyRateXML(data []byte) ([]RatePoint, error) {
	var env soapEnvelope
	if err := xml.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("cbr: xml unmarshal envelope: %w", err)
	}

	inner := strings.TrimSpace(env.Body.Response.Result.InnerXML)
	if inner == "" {
		return nil, fmt.Errorf("cbr: empty KeyRateXMLResult")
	}

	var doc keyRateXMLDoc
	if err := xml.Unmarshal([]byte(inner), &doc); err != nil {
		return nil, fmt.Errorf("cbr: xml unmarshal inner: %w", err)
	}

	if len(doc.Items) == 0 {
		return nil, fmt.Errorf("cbr: empty key rate response")
	}

	points := make([]RatePoint, 0, len(doc.Items))
	for _, it := range doc.Items {
		// ЦБ возвращает дату в формате RFC3339, например "2022-08-31T00:00:00+03:00"
		if len(it.DT) < 10 {
			return nil, fmt.Errorf("cbr: invalid date format %q", it.DT)
		}

		dt, err := time.Parse("2006-01-02", it.DT[:10])
		if err != nil {
			return nil, fmt.Errorf("cbr: parse date %q: %w", it.DT, err)
		}
		points = append(points, RatePoint{
			Date: dt,
			Rate: it.Rate / 100.0,
		})
	}

	sort.Slice(points, func(i, j int) bool {
		return points[i].Date.Before(points[j].Date)
	})
	return points, nil
}
