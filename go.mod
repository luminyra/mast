module github.com/luminyra/mast

go 1.27.0

require (
	github.com/jackc/pgx/v5 v5.13.0
	github.com/luminyra/cask v0.7.0
	github.com/luminyra/codec v0.6.0
	github.com/luminyra/conf v0.5.1
	github.com/luminyra/disc v0.5.2
	github.com/luminyra/disc/consul v0.5.2
	github.com/luminyra/dove v0.5.2
	github.com/luminyra/dove/nats v0.7.3
	github.com/luminyra/dove/outbox v0.5.1
	github.com/luminyra/errs v0.2.0
	github.com/luminyra/hail v0.9.3
	github.com/luminyra/ioc v0.4.0
	github.com/luminyra/mast/api v0.1.0
	github.com/luminyra/obs/otelcask v0.1.4
	github.com/luminyra/obs/oteldove v0.3.0
	github.com/luminyra/obs/otelhail v0.1.2
	github.com/luminyra/obs/otelresil v0.3.1
	github.com/luminyra/obs/oteltrans v0.5.0
	github.com/luminyra/obs/telemetry v0.9.0
	github.com/luminyra/ordo v0.1.0
	github.com/luminyra/resil v0.7.2
	github.com/luminyra/seal v0.9.2
	github.com/luminyra/silo v0.2.1
	github.com/luminyra/sl v0.7.1
	github.com/luminyra/srv v0.8.2
	github.com/luminyra/tick v0.3.1
	github.com/luminyra/till/api v0.4.1
	github.com/luminyra/trans v0.7.1
	github.com/luminyra/trans/rest v0.6.1
	github.com/luminyra/trans/rpc v0.7.1
	github.com/luminyra/vane v0.1.0
	github.com/luminyra/veto v0.3.3
	github.com/luminyra/wake v0.2.2
	github.com/luminyra/ward/event v0.2.0
	github.com/luminyra/ward/sdk v0.8.3
	github.com/luminyra/writ v0.5.0
	github.com/luminyra/writ/otelwrit v0.3.0
	github.com/luminyra/writ/writsql v0.5.0
	github.com/nats-io/nats.go v1.56.0
	google.golang.org/grpc v1.86.0
	google.golang.org/protobuf v1.36.12
)

tool github.com/luminyra/cask/caskvet/cmd/caskvet

replace github.com/luminyra/mast/api => ./api
