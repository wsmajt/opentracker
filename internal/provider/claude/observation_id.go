package claude

// ObservationCredential is derived from the exact selected credential before
// fetching. The collector wraps it in an installation-local keyed identity.
func (p *ClaudeProvider) ObservationCredential() string {
	return p.CacheIdentity()
}
