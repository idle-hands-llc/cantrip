USER_PREFIX := $(HOME)/.local
BIN := $(USER_PREFIX)/bin/cantrip
PREFIX ?= /usr/local
DESTDIR ?=
# Release packages pass the version; source builds take it from Git.
VERSION :=
UV_BIN ?= $(PREFIX)/bin/uv
QSB ?= $(CANTRIP_QSB)
ASR_FILES := local-asr/server.py local-asr/pyproject.toml local-asr/uv.lock
PLUGIN_FILES := $(wildcard omarchy-plugin/*.qml) omarchy-plugin/manifest.json
LICENSE_FILES := LICENSE THIRD_PARTY_NOTICES.md
LINUX_DESKTOP := packaging/linux/cantrip.desktop
LINUX_ICON := packaging/linux/cantrip.png
ICON_PATH := share/icons/hicolor/256x256/apps/cantrip.png
LINUX_RENDERER := bin/cantrip-theme-render
OVERLAY_FILES := overlay/shell.qml overlay/GlowEffect.qml bin/edge-glow.frag.qsb
INSTALL_FILES := bin/cantrip $(LINUX_RENDERER) $(OVERLAY_FILES) $(ASR_FILES) $(PLUGIN_FILES) $(LICENSE_FILES) $(LINUX_DESKTOP) $(LINUX_ICON)

.PHONY: build build-darwin shader linux-renderer test check-mac setup update install install-built install-local-asr uninstall

shader:
	mkdir -p bin
	CANTRIP_QSB="$(QSB)" go run ./cmd/glow-shader bin/edge-glow.frag.qsb

linux-renderer:
	@mkdir -p bin
	@set -eu; \
	flags=$$(pkg-config --cflags --libs Qt6Quick Qt6OpenGL) || { echo 'cantrip: building the theme renderer requires pkg-config and Qt 6 Quick/OpenGL development libraries' >&2; exit 1; }; \
	$(CXX) -std=c++17 -fPIC $(CPPFLAGS) $(CXXFLAGS) -o $(LINUX_RENDERER) overlay/cantrip-theme-render.cpp $(LDFLAGS) $$flags

build: shader linux-renderer
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o bin/cantrip ./cmd/cantrip

build-darwin:
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o bin/cantrip-darwin-arm64 ./cmd/cantrip

test:
	go vet ./...
	go test -race ./...

check-mac:
	@set -eu; \
	if [ "$$(uname -s)" != Darwin ]; then echo 'check-mac requires macOS and the Xcode Metal toolchain' >&2; exit 1; fi; \
	scratch="$$(mktemp -d "$${TMPDIR:-/tmp}/cantrip-check.XXXXXX")"; \
	trap 'rm -rf "$$scratch"' EXIT; \
	snapshot() { \
		for path in macos/build/Cantrip.app "$(BIN)"; do \
			if [ -e "$$path" ] || [ -L "$$path" ]; then \
				find -s "$$path" -exec stat -f '%N:%d:%i:%p:%z:%m:%c' {} \; -type f -exec shasum -a 256 {} \;; \
			fi; \
		done; \
	}; \
	snapshot > "$$scratch/before"; \
	swift test --package-path macos --scratch-path "$$scratch/swift"; \
	bash macos/scripts/bundle.sh --ad-hoc "$$scratch"; \
	app="$$scratch/Cantrip.app"; \
	codesign --verify --deep --strict "$$app"; \
	for notice in $(LICENSE_FILES); do cmp "$$notice" "$$app/Contents/Resources/$$notice"; done; \
	shader="$$(find "$$app/Contents/Resources/CantripApp_CantripApp.bundle" -type f -name EdgeGlow.metal)"; \
	cmp macos/Sources/CantripApp/EdgeGlow.metal "$$shader"; \
	xcrun --sdk macosx metal -c "$$shader" -o "$$scratch/EdgeGlow.air"; \
	xcrun --sdk macosx metallib "$$scratch/EdgeGlow.air" -o "$$scratch/EdgeGlow.metallib"; \
	snapshot > "$$scratch/after"; \
	cmp "$$scratch/before" "$$scratch/after"

setup:
	@case "$$(uname -s)" in \
		Darwin) bash macos/scripts/setup.sh ;; \
		Linux) bash scripts/linux.sh source-setup "$(or $(QSB),/usr/lib/qt6/bin/qsb)" "$(BIN)" ;; \
		*) echo 'make setup requires Apple Silicon macOS or a supported Hyprland Linux session' >&2; exit 1 ;; \
	esac

update:
	bash scripts/update.sh "$(BIN)"

install-local-asr:
	@bash scripts/linux.sh idle "$(BIN)"
	-systemctl --user reset-failed cantrip-asr.service
	timeout 20s systemctl --user restart cantrip-asr.service

# Package only prebuilt artifacts. DESTDIR is for paths on disk, never in units.
install: $(INSTALL_FILES)
	@set -eu; \
	case "$(PREFIX)/" in /*/../*|/../*) echo 'cantrip: PREFIX cannot contain ..' >&2; exit 1 ;; /*) ;; *) echo 'cantrip: PREFIX must be absolute' >&2; exit 1 ;; esac; \
	root="$(DESTDIR)$(PREFIX)"; \
	if [ -L "$$root/share/cantrip/overlay" ]; then rm "$$root/share/cantrip/overlay"; fi; \
	install -D -m 755 bin/cantrip "$$root/bin/cantrip"; \
	install -D -m 755 $(LINUX_RENDERER) "$$root/lib/cantrip/cantrip-theme-render"; \
	install -D -m 644 scripts/linux.sh "$$root/lib/cantrip/linux.sh"; \
	install -D -m 644 $(LINUX_DESKTOP) "$$root/share/applications/cantrip.desktop"; \
	install -D -m 644 $(LINUX_ICON) "$$root/$(ICON_PATH)"; \
	install -d "$$root/lib/cantrip/local-asr" "$$root/lib/systemd/user" "$$root/share/cantrip/overlay" \
		"$$root/share/cantrip/omarchy-plugin" "$$root/share/licenses/cantrip"; \
	install -m 644 $(ASR_FILES) "$$root/lib/cantrip/local-asr/"; \
	install -m 644 $(OVERLAY_FILES) "$$root/share/cantrip/overlay/"; \
	install -m 644 $(PLUGIN_FILES) "$$root/share/cantrip/omarchy-plugin/"; \
	install -m 644 $(LICENSE_FILES) "$$root/share/licenses/cantrip/"; \
	for unit in cantrip.service cantrip-overlay.service cantrip-asr.service; do \
		bash scripts/render-unit.sh "systemd/$$unit" "$(PREFIX)" "$(UV_BIN)" > "$$root/lib/systemd/user/$$unit"; \
		chmod 644 "$$root/lib/systemd/user/$$unit"; \
	done

install-built: $(INSTALL_FILES)
	@bash scripts/linux.sh idle "$(BIN)"
	@bash scripts/linux.sh stage-source "$(USER_PREFIX)"
	systemctl --user daemon-reload
	@bash scripts/linux.sh idle "$(BIN)"
	timeout 20s systemctl --user restart cantrip-overlay.service cantrip.service

uninstall:
	@if [ -x "$(BIN)" ]; then "$(BIN)" setup --remove; else bash scripts/linux.sh disable-units "$(USER_PREFIX)/lib/systemd/user"; fi
	rm -f "$(BIN)" $(addprefix "$(USER_PREFIX)/lib/systemd/user/",cantrip.service cantrip-overlay.service cantrip-asr.service) "$(USER_PREFIX)/share/applications/cantrip.desktop" "$(USER_PREFIX)/$(ICON_PATH)" "$(USER_PREFIX)/share/cantrip/local-asr/server.py"
	@if [ -L "$(USER_PREFIX)/share/cantrip/overlay" ]; then rm "$(USER_PREFIX)/share/cantrip/overlay"; fi
	rm -f "$(USER_PREFIX)/lib/cantrip/linux.sh" "$(USER_PREFIX)/lib/cantrip/cantrip-theme-render" $(addprefix "$(USER_PREFIX)/share/licenses/cantrip/",$(LICENSE_FILES))
	rm -f $(addprefix "$(USER_PREFIX)/share/cantrip/overlay/",$(notdir $(OVERLAY_FILES))) $(addprefix "$(USER_PREFIX)/lib/cantrip/",$(ASR_FILES)) $(addprefix "$(USER_PREFIX)/share/cantrip/",$(PLUGIN_FILES))
	@rmdir "$(USER_PREFIX)/share/cantrip/overlay" "$(USER_PREFIX)/share/cantrip/omarchy-plugin" "$(USER_PREFIX)/share/cantrip/local-asr" "$(USER_PREFIX)/share/cantrip" "$(USER_PREFIX)/lib/cantrip/local-asr" "$(USER_PREFIX)/lib/cantrip" "$(USER_PREFIX)/share/licenses/cantrip" 2>/dev/null || true
	@printf '%s\n' \
		'Retained: ~/.config/cantrip, recordings under $${XDG_STATE_HOME:-$$HOME/.local/state}/cantrip, and the uv/Hugging Face caches (normally ~/.cache/uv and ~/.cache/huggingface).' \
		'The daemon state file can contain the full last transcript: $${XDG_RUNTIME_DIR:-$${TMPDIR:-/tmp}/cantrip-$$(id -u)}/cantrip-state.json, or the path set by CANTRIP_STATE_FILE in the daemon environment.' \
		'Remove private files manually if you no longer want them; caches may be shared.'
