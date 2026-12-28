#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-1.0.0}"
OUT_DIR="${2:-dist}"
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo dev)"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildDate=${BUILD_DATE}"

rm -rf "${OUT_DIR}"
mkdir -p "${OUT_DIR}"

# Format: name:bundle:goos:goarch:goarm:tags:abi:ext:archive
TARGETS=(
  "linux-amd64:linux:linux:amd64:::: :tar.gz"
  "linux-arm64:linux:linux:arm64:::: :tar.gz"
  "linux-armv7:linux:linux:arm:7::: :tar.gz"
  "android-arm64:android:android:arm64::androidvpn:arm64-v8a: :tar.gz"
  "android-armv7:android:linux:arm:7:androidvpn:armeabi-v7a: :tar.gz"
  "android-amd64:android:linux:amd64::androidvpn:x86_64: :tar.gz"
  "windows-amd64:windows:windows:amd64::::.exe:zip"
  "windows-arm64:windows:windows:arm64::::.exe:zip"
)

for entry in "${TARGETS[@]}"; do
  IFS=':' read -r NAME BUNDLE GOOS GOARCH GOARM TAGS ABI EXT ARCHIVE <<< "${entry}"
  EXT="${EXT// /}"
  BIN_NAME="tgbalancer-${NAME}${EXT}"
  BIN_PATH="${OUT_DIR}/${BIN_NAME}"

  echo "Building ${BIN_NAME} (${GOOS}/${GOARCH}${GOARM:+v${GOARM}}${TAGS:+ tags=${TAGS}})..."
  if [[ -n "${TAGS}" ]]; then
    CGO_ENABLED=0 GOOS="${GOOS}" GOARCH="${GOARCH}" GOARM="${GOARM}" \
      go build -trimpath -tags "${TAGS}" -ldflags "${LDFLAGS}" -o "${BIN_PATH}" ./cmd/tgbalancer
  else
    CGO_ENABLED=0 GOOS="${GOOS}" GOARCH="${GOARCH}" GOARM="${GOARM}" \
      go build -trimpath -ldflags "${LDFLAGS}" -o "${BIN_PATH}" ./cmd/tgbalancer
  fi

  if [[ -n "${ABI}" ]]; then
    mkdir -p "android/app/src/main/jniLibs/${ABI}"
    cp "${BIN_PATH}" "android/app/src/main/jniLibs/${ABI}/libtgbalancer.so"
  fi

  STAGE="${OUT_DIR}/stage-${NAME}"
  mkdir -p "${STAGE}"
  cp "${BIN_PATH}" "${STAGE}/tgbalancer${EXT}"
  cp config.example.json "${STAGE}/config.example.json"
  cp README.md "${STAGE}/README.md"

  if [[ "${BUNDLE}" == "linux" ]]; then
    cp deploy/tgbalancer.service "${STAGE}/tgbalancer.service"
    cp deploy/install-linux.sh "${STAGE}/install-linux.sh"
    chmod +x "${STAGE}/tgbalancer" "${STAGE}/install-linux.sh"
  elif [[ "${BUNDLE}" == "android" ]]; then
    cp deploy/run-android-termux.sh "${STAGE}/run-android-termux.sh"
    chmod +x "${STAGE}/tgbalancer" "${STAGE}/run-android-termux.sh"
  fi

  if [[ "${ARCHIVE}" == "zip" ]]; then
    (cd "${STAGE}" && zip -q -r "../tgbalancer-${VERSION}-${NAME}.zip" .)
  else
    tar -czf "${OUT_DIR}/tgbalancer-${VERSION}-${NAME}.tar.gz" -C "${STAGE}" .
  fi
  rm -rf "${STAGE}"
done

(cd "${OUT_DIR}" && sha256sum tgbalancer-* > SHA256SUMS.txt)
ls -lh "${OUT_DIR}"
