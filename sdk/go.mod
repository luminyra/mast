module github.com/luminyra/mast/sdk

go 1.27

require (
	github.com/luminyra/disc v0.5.2
	github.com/luminyra/hail v0.9.3
	github.com/luminyra/mast/api v0.1.0
	github.com/luminyra/resil v0.7.2
	github.com/luminyra/trans/rpc v0.7.1
	github.com/luminyra/vane v0.1.0
	google.golang.org/grpc v1.86.0
	google.golang.org/protobuf v1.36.12
)

replace github.com/luminyra/mast/api => ../api
