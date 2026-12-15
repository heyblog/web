module heyblog-worker

go 1.27.5

require (
	github.com/google/uuid v1.6.0
	heyblog.local/edgerequest v0.0.0
	heyblog.local/taskprotocol v0.0.0
)

require (
	github.com/robfig/cron/v3 v3.0.1 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace heyblog.local/edgerequest => ../../packages/go/edgerequest

replace heyblog.local/taskprotocol => ../../packages/go/taskprotocol
