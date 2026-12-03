package copilot

// ObservationCredential lets the normalized collector identify the exact
// credential generation used to fetch a report. It must not be printed.
func (p *copilotProvider) ObservationCredential() string {
	return p.token
}
