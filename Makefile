# The release of prusa-connect this driver is built and tested against.
PCL_VERSION ?= 0.1.0-beta.2
UPSTREAM    := .upstream/prusa-connect
# A local image. The published ones are built by
# https://github.com/hanzov69/prusa-connect-u1 for every Prusa Connect release.
IMAGE       ?= prusa-connect-u1:$(PCL_VERSION)-dev
PLATFORM    ?= linux/amd64

.PHONY: upstream test server sim image

upstream: ## check out prusa-connect at PCL_VERSION, for the sdk and the server
	@if [ -d $(UPSTREAM)/.git ]; then \
		git -C $(UPSTREAM) fetch -q --depth 1 origin tag v$(PCL_VERSION) && git -C $(UPSTREAM) checkout -q v$(PCL_VERSION); \
	else \
		git clone -q --depth 1 --branch v$(PCL_VERSION) https://github.com/prusa3d/prusa-connect.git $(UPSTREAM); \
	fi

test: ## the conformance suite and the driver's own cases, against the simulated U1
	go vet ./...
	go test -race -count=1 ./...

server: ## a server binary with the driver and no web app, for trying it locally
	cd $(UPSTREAM) && go run ./cmd/compose-build --config $(CURDIR)/build.minimal.yaml

sim: ## a simulated U1 on 127.0.0.1:7125
	go run ./cmd/u1-sim -addr 127.0.0.1:7125

image: ## the official image with the driver compiled in
	docker build -f $(UPSTREAM)/docker/server/Dockerfile --target app-builder -t pcl-app-builder $(UPSTREAM)
	docker build --platform $(PLATFORM) --build-arg PCL_VERSION=$(PCL_VERSION) -t $(IMAGE) .
