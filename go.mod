module github.com/sineferro/flightpath

go 1.27

toolchain go1.27.5

require (
	github.com/danielgtaylor/huma/v2 v2.41.0
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3
	github.com/sineferro/libhootl v0.5.0
	github.com/spf13/cobra v1.10.2
	github.com/spf13/pflag v1.1.0
	go.yaml.in/yaml/v3 v3.0.6
	golang.org/x/net v0.65.0
	golang.org/x/sys v0.51.0
	google.golang.org/grpc v1.86.0
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/getsentry/sentry-go v0.50.1 // indirect
	github.com/graph-gophers/graphql-go v1.11.3 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/yuin/goldmark v1.8.8 // indirect
	golang.org/x/text v0.45.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261221170044-6871568f69e5 // indirect
)

tool github.com/sineferro/libhootl/cmd/release
