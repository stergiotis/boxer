package streamegress

// The wire forms, plain CBOR structs through buscodec with a version byte.
// Protocol and endpoint are the subject's last tokens, not fields: the bus's
// publish check is what enforces them.

const wireVersion uint8 = 1

// wireRequest is the envelope on runtime.net.stream.open.<protocol>.<endpoint>.
type wireRequest struct {
	V       uint8  `json:"v"`
	Purpose string `json:"purpose,omitempty"`
	// Port is the port on this machine, for [EndpointLocal] only.
	Port uint16 `json:"port,omitempty"`
	// OnBehalfTask names the agent task whose work this is; empty for the
	// app's own.
	OnBehalfTask string `json:"obo_task,omitempty"`
}

// wireReply is a token, or a refusal with its reason.
type wireReply struct {
	V       uint8  `json:"v"`
	Token   string `json:"token,omitempty"`
	Refused bool   `json:"refused,omitempty"`
	Reason  string `json:"reason,omitempty"`
}
