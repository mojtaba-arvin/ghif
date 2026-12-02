package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type KavenegarDelivery struct {
	apiKey   string
	template string
	endpoint string
	client   *http.Client
}

func NewKavenegarDelivery(apiKey, template string) (*KavenegarDelivery, error) {
	if strings.TrimSpace(apiKey) == "" || strings.TrimSpace(template) == "" {
		return nil, errors.New("kavenegar credentials and template are required")
	}
	return &KavenegarDelivery{
		apiKey: apiKey, template: template,
		endpoint: "https://api.kavenegar.com/v1",
		client: &http.Client{
			Timeout:       8 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (d *KavenegarDelivery) Send(ctx context.Context, destination, code string) error {
	endpoint := strings.TrimRight(d.endpoint, "/") + "/" + url.PathEscape(d.apiKey) + "/verify/lookup.json"
	form := url.Values{
		"receptor": {destination},
		"token":    {code},
		"template": {d.template},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return ErrDeliveryUnavailable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := d.client.Do(req)
	if err != nil {
		return ErrDeliveryUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ErrDeliveryUnavailable
	}
	var result struct {
		Return struct {
			Status int `json:"status"`
		} `json:"return"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&result); err != nil {
		return ErrDeliveryUnavailable
	}
	if result.Return.Status != 200 {
		return fmt.Errorf("%w", ErrDeliveryUnavailable)
	}
	return nil
}
