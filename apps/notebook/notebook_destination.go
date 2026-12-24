package notebook

import (
	"slices"

	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/sessiondata"
)

// RunDestination is the grant destination a notebook's statements reach:
// the server the environment names, "" when it names none.
func RunDestination() (dest string) {
	if u := chclient.ConfigFromEnv().URL; u != "" {
		if host := sessiondata.EndpointHost(u); host != "" {
			dest = sessiondata.DestinationServer(host)
		}
	}
	return
}

// RunDestinations is RunDestination as a manifest declares it
// (LaunchDestinations): the request that opens a window whose main work is
// a run asks for the server too.
func RunDestinations() (dests []string) {
	if d := RunDestination(); d != "" {
		dests = []string{d}
	}
	return
}

// CheckRunDestination refuses an agent's call that would send statements to
// dest where its task's grant does not list it (ADR-0269 §SD6); what says
// what the call does, as "running the records". The person's own call, and
// one that reaches no server, pass. It reads the grant the call carries and
// decides nothing of its own.
func CheckRunDestination(call app.OperationCall, dest string, what string) (err error) {
	obo := call.OnBehalfOf
	if obo == nil || dest == "" || slices.Contains(obo.Destinations, dest) {
		return nil
	}
	return app.RefuseForDestinations(what+" reads "+dest+", which the task's grant does not list", dest)
}
