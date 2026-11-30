// The Snapmaker U1 dialect for Prusa Connect, as a module of its own.
//
// The sdk module carries no published version, so it is resolved from a
// checkout of prusa-connect at the release this driver is built into. `make
// upstream` puts that checkout at .upstream/prusa-connect. A composed build
// resolves the sdk in its own composition module, where this replace does not
// bind.
module github.com/hanzov69/pcl-u1-driver

go 1.26.11

require (
	github.com/gorilla/websocket v1.5.3
	github.com/prusa3d/prusa-connect/sdk v0.0.0
	github.com/stretchr/testify v1.12.1
)

require go.yaml.in/yaml/v3 v3.0.5 // indirect

replace github.com/prusa3d/prusa-connect/sdk => ./.upstream/prusa-connect/sdk
