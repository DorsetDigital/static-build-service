# Initial service contract

The service is independent of CMS, cloud and build framework. All operational values are supplied by an external JSON configuration file selected with STATIC_BUILD_CONFIG. Never commit real configuration or credentials.

POST /builds accepts target and idempotencyKey. GET /builds/{id} returns status, externalId and message. Bearer credentials are scoped to a target. Repeated submissions return the same job. Jobs are persisted before acceptance. Only configured executable paths and arguments are executed; no request-supplied commands. A single worker serialises execution initially. Publication runs only after a successful build. Success means publication completed. Interrupted running jobs become Unknown on restart; no automatic replay. Cancellation is deliberately unsupported initially, until process-tree and publication cancellation semantics are proven.

The initial local executor uses external commands. A future executor can use remote workers without changing the HTTP contract. Production deployment, release locking with code deployment, retention, TLS termination and publication scripts are separate integration work. Logs are local, not exposed by HTTP in this increment. Use an isolated service account and protected state/configuration directories. Docker group membership is privileged. Do not expose the listener publicly.
