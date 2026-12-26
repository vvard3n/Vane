GO := $(shell which go 2>/dev/null || echo /opt/homebrew/bin/go)
APP_NAME := Vane
VERSION ?= 1.1.0
LDFLAGS := -s -w -X main.version=$(VERSION)
TAGS := production
DIST_APP := dist/$(APP_NAME).app
DMG_OUT ?= dist/$(APP_NAME)-$(VERSION).dmg

ifeq ($(shell uname -s),Darwin)
  CGO_ARCH :=
  ifeq ($(GOARCH),amd64)
    CGO_ARCH := -arch x86_64
  else ifeq ($(GOARCH),arm64)
    CGO_ARCH := -arch arm64
  endif
  export CGO_CFLAGS  = $(strip -mmacosx-version-min=12.0 $(CGO_ARCH))
  export CGO_LDFLAGS = $(strip -mmacosx-version-min=12.0 $(CGO_ARCH))
  ifneq ($(GOARCH),)
    export GOARCH
    export CGO_ENABLED = 1
  endif
endif
ifeq ($(shell uname -s),Linux)
  TAGS += gtk3
endif

.PHONY: all build app dmg web nogui test clean

all: app

build:
	mkdir -p build/bin
	$(GO) build -tags "$(TAGS)" -trimpath -ldflags="$(LDFLAGS)" -o build/bin/$(APP_NAME) .

app: build
	rm -rf $(DIST_APP)
	mkdir -p $(DIST_APP)/Contents/MacOS $(DIST_APP)/Contents/Resources
	cp build/bin/$(APP_NAME) $(DIST_APP)/Contents/MacOS/$(APP_NAME)
	cp build/darwin/AppIcon.icns $(DIST_APP)/Contents/Resources/AppIcon.icns
	cp build/darwin/Info.plist $(DIST_APP)/Contents/Info.plist
	/usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString $(VERSION)" $(DIST_APP)/Contents/Info.plist
	@if [ -d App.icon ] && command -v xcrun >/dev/null 2>&1; then \
		rm -rf build/actool && mkdir -p build/actool; \
		if xcrun actool App.icon --compile build/actool --platform macosx --minimum-deployment-target 12.0 --app-icon App --output-partial-info-plist build/actool/partial.plist >/dev/null 2>&1 && [ -f build/actool/Assets.car ]; then \
			cp build/actool/Assets.car $(DIST_APP)/Contents/Resources/Assets.car; \
			if [ -f build/actool/App.icns ]; then \
				cp build/actool/App.icns $(DIST_APP)/Contents/Resources/AppIcon.icns; \
			fi; \
		fi; \
		rm -rf build/actool; \
	fi
	chmod +x $(DIST_APP)/Contents/MacOS/$(APP_NAME)
	codesign --force --deep --sign - $(DIST_APP)
	@echo "Built bundle: $(CURDIR)/$(DIST_APP)"

dmg: app
	rm -rf build/dmg-stage "$(DMG_OUT)"
	mkdir -p build/dmg-stage "$(dir $(DMG_OUT))"
	cp -R "$(DIST_APP)" build/dmg-stage/
	ln -s /Applications build/dmg-stage/Applications
	hdiutil create -volname "$(APP_NAME)" -srcfolder build/dmg-stage -ov -format UDZO "$(DMG_OUT)"
	rm -rf build/dmg-stage
	@echo "Built DMG: $(DMG_OUT)"

nogui:
	mkdir -p build/bin
	CGO_ENABLED=0 $(GO) build -tags "nogui" -trimpath -ldflags="$(LDFLAGS)" -o build/bin/vane-nogui .

web: build
	./build/bin/$(APP_NAME) web

test:
	$(GO) vet ./...
	$(GO) test -race ./...

clean:
	rm -rf build/bin build/actool build/dmg-stage dist
