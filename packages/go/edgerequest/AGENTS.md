# Edge Request Library

Own URL validation, byte-preserving Edge transport, returned chain validation,
timeouts and initial authorization. Receive endpoints and authorizer
from callers. Do not import applications, database code or business parsers.

`go.mod` owns dependencies; `mise.toml` owns check, test and verify commands.
Coordinate the wire contract with `apps/edge`. Tests use isolated HTTP servers;
they do not establish real provider behavior.

Keep local TLS trust opt-in. Edge owns target DNS and synthetic demo answers. Never change the default resolver or system trust.

Keep site integration examples in `proof/examples` independent of application code.
Share deterministic public verification fixtures in `proof/testdata` with Edge tests.
