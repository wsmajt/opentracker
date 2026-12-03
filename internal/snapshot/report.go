package snapshot

import "time"

const SchemaVersion = 1

type Code string

const (
	CodeUnavailable     Code = "unavailable"
	CodeNotConfigured   Code = "not_configured"
	CodeKeyring         Code = "keyring"
	CodeAuth            Code = "auth"
	CodeRateLimit       Code = "rate_limit"
	CodeNetwork         Code = "network"
	CodeInvalidResponse Code = "invalid_response"
	CodeUnsupported     Code = "unsupported"
)

func (c Code) Error() string { return string(c) }

type Error struct {
	Provider string  `json:"provider"`
	SourceID *string `json:"sourceId"`
	Code     Code    `json:"code"`
}

type Report struct {
	SchemaVersion int            `json:"schemaVersion"`
	Observations  []Observation  `json:"observations"`
	Errors        []Error        `json:"errors"`
	Subscriptions []Subscription `json:"subscriptions,omitempty"`
}

func NewReport() Report {
	return Report{SchemaVersion: SchemaVersion, Observations: []Observation{}, Errors: []Error{}}
}

type Subscription struct {
	Provider      string `json:"provider"`
	Plan          string `json:"plan,omitempty"`
	ActiveUntil   string `json:"activeUntil"`
	ExactDate     bool   `json:"exactDate,omitempty"`
	WillRenew     *bool  `json:"willRenew,omitempty"`
	Source        string `json:"source"`
	BillingPeriod string `json:"billingPeriod,omitempty"`
}

type Observation struct {
	Provider     string    `json:"provider"`
	Transport    string    `json:"transport"`
	SourceID     *string   `json:"sourceId"`
	ObservedAt   time.Time `json:"observedAt"`
	Windows      []Window  `json:"windows,omitempty"`
	Amounts      []Amount  `json:"amounts,omitempty"`
	CreditUsage  []Credit  `json:"creditUsage,omitempty"`
	Billing      *Billing  `json:"billing,omitempty"`
	Experimental *bool     `json:"experimental,omitempty"`
}

type Window struct {
	Key           string     `json:"key"`
	Group         string     `json:"group,omitempty"`
	UsedPercent   float64    `json:"usedPercent"`
	WindowSeconds *int64     `json:"windowSeconds,omitempty"`
	ResetsAt      *time.Time `json:"resetsAt,omitempty"`
}

type AmountKind string

const (
	Balance   AmountKind = "balance"
	Spend     AmountKind = "spend"
	Limit     AmountKind = "limit"
	Remaining AmountKind = "remaining"
)

type Amount struct {
	Kind     AmountKind `json:"kind"`
	Value    string     `json:"value"`
	Currency string     `json:"currency"`
	Period   string     `json:"period,omitempty"`
}

type Credit struct {
	Kind     string `json:"kind"`
	Unit     string `json:"unit,omitempty"`
	Period   string `json:"period,omitempty"`
	Value    string `json:"value,omitempty"`
	Gross    string `json:"grossQuantity,omitempty"`
	Discount string `json:"discountQuantity,omitempty"`
	Net      string `json:"netQuantity,omitempty"`
}

type Billing struct {
	Plan         string `json:"plan,omitempty"`
	Mode         string `json:"mode,omitempty"`
	Available    *bool  `json:"available,omitempty"`
	HasLimit     *bool  `json:"hasLimit,omitempty"`
	IncludesBYOK *bool  `json:"includesByok,omitempty"`
	LimitReset   string `json:"limitReset,omitempty"`
}
