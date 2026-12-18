// Package natsbus is an app.BusI backed by a NATS core connection — the
// cross-process transport for telemetry planes such as sysmetricsbus
// (ADR-0090 P3) and coveragebus. In-process AppI capability enforcement and
// host brokers run on inprocbus; natsbus is pure pub/sub (no JetStream, no KV;
// ADR-0090 SD4) for connecting to an external NATS server.
//
// Authorization is the one deliberate asymmetry vs inprocbus. Subject
// permissions belong on the NATS server (per-app NKey/JWT, ADR-0026 §SD4),
// so this client does not re-check manifest SubjectFilter caps in-process.
// The AppId rides as the connection name so server-side ACLs and monitoring
// can attribute traffic.
package natsbus
