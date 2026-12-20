package main

import "time"

// Selected for the current session. Shared setup starts at SSH, after the
// provider has provisioned a server and a stable public address.
type cloudProvider interface {
	memory() memoryProfile
	infrastructure(cloudState) provisionPlan
	runInfrastructureStep(stepName, config, string) (config, string, commandResult, error)
	publicIP(config) (string, commandResult, error)
	runSSH(config, time.Duration, string) (commandResult, error)
	upload(config, string, string) (commandResult, error)
	interactiveSSHArgs(config) ([]string, error)
	serverStatus(config) (commandResult, error)
	power(config, string) (commandResult, error)
	removeVM(config) (commandResult, error)
}

type googleProvider struct{}
