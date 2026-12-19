STEAMPIPE_INSTALL_DIR ?= ~/.steampipe
BUILD_TAGS = netgo

.PHONY: install test vet

install:
	go build -trimpath -o $(STEAMPIPE_INSTALL_DIR)/plugins/hub.steampipe.io/plugins/paymos-labs/paymos@latest/steampipe-plugin-paymos.plugin -tags "$(BUILD_TAGS)" .

vet:
	go vet ./...

test:
	go test -race -count=1 -v ./...
