package provider

type FailureKind uint8

const (
	FailureAuth FailureKind = iota + 1
	FailureRateLimit
	FailureKeyring
	FailureNetwork
)

type Failure struct {
	Kind FailureKind
	err  error
}

// WithFailure labels an error without changing its message or cause.
func WithFailure(kind FailureKind, err error) error {
	if err == nil {
		return nil
	}
	return &Failure{Kind: kind, err: err}
}

func (e *Failure) Error() string { return e.err.Error() }
func (e *Failure) Unwrap() error { return e.err }
