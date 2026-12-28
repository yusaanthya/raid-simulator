# binary file path
BIN_DIR := bin

# build version var
VERSION ?= dev

VERSION_VAR := github.com/yusaanthya/raid-simulator/internal/config.Version

# supported platforms
OS_LIST := windows darwin linux
ARCH_LIST := amd64 arm64

.PHONY: all test clean

# build all platforms
all: $(foreach OS,$(OS_LIST),$(foreach ARCH,$(ARCH_LIST),build-$(OS)-$(ARCH)))

define build_raid_simulator
.PHONY: build-$(1)-$(2)
build-$(1)-$(2):
	@mkdir -p $(BIN_DIR)/log
	GOOS=$(1) GOARCH=$(2) go build -trimpath -ldflags="-X '$(VERSION_VAR)=$(VERSION)'" -o $(BIN_DIR)/raid_simulator_$(1)_$(2)$(if $(filter windows,$(1)),.exe,) ./cmd
endef
$(foreach OS,$(OS_LIST),$(foreach ARCH,$(ARCH_LIST),$(eval $(call build_raid_simulator,$(OS),$(ARCH)))))

test:
	go test -race ./...

clean:
	rm -rf $(BIN_DIR)
