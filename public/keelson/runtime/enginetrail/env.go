package enginetrail

import "github.com/stergiotis/boxer/public/config/env"

// The reader's settings (ADR-0421 (proposed) §SD2, registered per ADR-0009).
var (
	// RequestLog is the path of the request log the reader follows.
	RequestLog = env.NewPath(env.Spec{
		Name:        "BOXER_ENGINE_LOG_REQUESTS",
		Description: "path of the request log a local inference server appends to (JSON lines: a run's start and stop, one line per request); the engine log reader stores each line as a row of the trail; unset, the request log is not read",
		Category:    env.CategoryObservability,
	})
	// ExpertLog is the path of the expert log the reader follows.
	ExpertLog = env.NewPath(env.Spec{
		Name:        "BOXER_ENGINE_LOG_EXPERTS",
		Description: "path of the expert log a local inference server appends to (JSON lines: per request, which experts the router chose at which site, how often and with what weight); the engine log reader stores each line as a row of the trail; unset, the expert log is not read",
		Category:    env.CategoryObservability,
	})
	// Poll is the wait between two passes that found nothing new.
	Poll = env.NewDuration(env.Spec{
		Name:        "BOXER_ENGINE_LOG_POLL",
		Default:     "2s",
		Description: "how long the engine log reader waits before it looks at its files again after finding nothing new",
		Category:    env.CategoryObservability,
	})
)

// ConfigFromEnv is the reader's configuration as the environment gives it.
func ConfigFromEnv() Config {
	return Config{RequestLog: RequestLog.Get(), ExpertLog: ExpertLog.Get(), Poll: Poll.Get()}
}
