package config

// Runtime contains the validated dependencies for the API process.
type Runtime struct {
	Supervisor Supervisor
	Shutdown   Shutdown
	Config                // HTTP and identity settings
	Acceptance Acceptance // Database, storage and key locations
	Jobs       Jobs       // Background processing
	Providers  Providers  // Credentials restricted to senders
	Health     Health     // Probe budgets
}

func LoadRuntime() (Runtime, error) {
	var r Runtime
	var err error
	if r.Config, err = Load(); err != nil {
		return r, err
	}
	if r.Acceptance, err = acceptanceSettings(r.Development); err != nil {
		return r, err
	}
	if r.Jobs, err = LoadJobs(r.Config, r.Acceptance.Database.OperationTimeout); err != nil {
		return r, err
	}
	if r.Providers, err = LoadProviders(r.Development, r.Jobs.Fake); err != nil {
		return r, err
	}
	err = r.loadOperations()
	return r, err
}
