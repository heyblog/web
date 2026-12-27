# Edge Request Library

Own public-target validation, byte-preserving Edge transport, bounded redirects,
timeouts and per-hop authorization. Receive endpoints, resolver and authorizer
from callers. Do not import applications, database code or business parsers.

`go.mod` owns dependencies; `mise.toml` owns check, test and verify commands.
Coordinate the wire contract with `apps/edge`. Tests use isolated HTTP servers;
they do not establish real provider behavior.

Keep local fixture resolution and TLS trust opt-in. Resolve only registered demo names
synthetically. Never change the default resolver or system trust.

Keep site integration examples in `proof/examples` independent of application code.
Share deterministic public verification fixtures in `proof/testdata` with Edge tests.
