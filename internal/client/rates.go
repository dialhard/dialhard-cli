package client

import (
	"regexp"
	"slices"
	"strings"
)

var (
	isoCountryRe       = regexp.MustCompile(`^[A-Za-z]{2}$`)
	e164Re             = regexp.MustCompile(`^\+[1-9]\d{6,14}$`)
	dialingPrefixRe    = regexp.MustCompile(`^\+?[1-9]\d{0,5}$`)
	destinationQueryRe = regexp.MustCompile(`^[A-Za-z0-9\s+\-'.,()]+$`)
	toolNameRe         = regexp.MustCompile(`^[a-z0-9_]+$`)
)

// SupportedCurrencies mirrors BillingV1::FxRates::SUPPORTED_CURRENCIES and mcp-facade/src/tools.js.
var SupportedCurrencies = []string{
	"USD", "EUR", "GBP", "JPY", "CHF", "CAD", "AUD", "NZD",
	"CNY", "HKD", "SGD", "INR", "KRW", "THB", "PHP", "MYR",
	"MXN", "BRL", "TRY", "ILS", "ZAR",
}

// NANPTerritoryISOByCode mirrors GeoHelper::NANP_TERRITORY_ISO_BY_CODE and mcp-facade/src/tools.js.
var NANPTerritoryISOByCode = map[string]string{
	"1242": "BS",
	"1246": "BB",
	"1264": "AI",
	"1268": "AG",
	"1284": "VG",
	"1340": "VI",
	"1345": "KY",
	"1441": "BM",
	"1473": "GD",
	"1649": "TC",
	"1658": "JM",
	"1664": "MS",
	"1670": "MP",
	"1671": "GU",
	"1684": "AS",
	"1721": "SX",
	"1758": "LC",
	"1767": "DM",
	"1784": "VC",
	"1787": "PR",
	"1809": "DO",
	"1829": "DO",
	"1849": "DO",
	"1868": "TT",
	"1869": "KN",
	"1876": "JM",
	"1939": "PR",
}

// IsValidE164 validates a strict E.164 phone number (+ followed by 7 to 15 digits, first non-zero).
func IsValidE164(s string) bool {
	return e164Re.MatchString(s)
}

// IsValidISO validates a 2-letter ISO 3166-1 alpha-2 country code.
func IsValidISO(s string) bool {
	return isoCountryRe.MatchString(s)
}

// IsSupportedCurrency checks whether a 3-letter currency code is supported.
func IsSupportedCurrency(s string) bool {
	return slices.Contains(SupportedCurrencies, strings.ToUpper(strings.TrimSpace(s)))
}

func normalizeCountryName(value string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(value))), " ")
}

func formatRateDisplay(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" || strings.HasSuffix(v, "/min") {
		return v
	}
	return v + "/min"
}

type rateCatalogEntry struct {
	Country     string  `json:"country"`
	ISOCode     string  `json:"iso_code"`
	PhoneCode   string  `json:"phone_code"`
	Region      string  `json:"region"`
	MinRate     float64 `json:"min_rate"`
	MaxRate     float64 `json:"max_rate"`
	RateDisplay string  `json:"rate_display"`
}

type rateCatalogResponse struct {
	From      string             `json:"from"`
	Currency  string             `json:"currency"`
	Countries []rateCatalogEntry `json:"countries"`
}

func matchByLongestPhoneCode(countries []rateCatalogEntry, digits string) []rateCatalogEntry {
	if strings.HasPrefix(digits, "1") && len(digits) >= 4 {
		if nanpISO, ok := NANPTerritoryISOByCode[digits[:4]]; ok {
			var matched []rateCatalogEntry
			for _, entry := range countries {
				if strings.EqualFold(entry.ISOCode, nanpISO) {
					matched = append(matched, entry)
				}
			}
			return matched
		}
	}

	bestLen := 0
	var matches []rateCatalogEntry
	for _, entry := range countries {
		code := entry.PhoneCode
		if code == "" || !strings.HasPrefix(digits, code) {
			continue
		}
		if len(code) > bestLen {
			bestLen = len(code)
			matches = []rateCatalogEntry{entry}
		} else if len(code) == bestLen {
			matches = append(matches, entry)
		}
	}
	return matches
}

func pickPrimaryMatch(matches []rateCatalogEntry) *rateCatalogEntry {
	if len(matches) == 0 {
		return nil
	}
	if len(matches) == 1 {
		return &matches[0]
	}
	for i := range matches {
		if strings.EqualFold(matches[i].ISOCode, "US") {
			return &matches[i]
		}
	}
	return &matches[0]
}
