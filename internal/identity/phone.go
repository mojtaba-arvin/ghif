package identity

import (
	"fmt"
	"strings"

	"github.com/nyaruka/phonenumbers/v2"
)

func NormalizePhone(value, region string) (string, error) {
	value = strings.TrimSpace(value)
	region = strings.ToUpper(strings.TrimSpace(region))
	if value == "" {
		return "", ErrInvalidPhone
	}
	if strings.HasPrefix(value, "+") {
		region = "ZZ"
	}
	if region == "" {
		region = "ZZ"
	}
	number, err := phonenumbers.Parse(value, region)
	if err != nil || !phonenumbers.IsValidNumber(number) || number.GetExtension() != "" {
		return "", fmt.Errorf("%w", ErrInvalidPhone)
	}
	return phonenumbers.Format(number, phonenumbers.E164), nil
}
