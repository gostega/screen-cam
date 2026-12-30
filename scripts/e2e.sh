#!/usr/bin/env bash
# e2e.sh — run cmd/e2e against a fresh screen-cam build on a virtual X
# display inside a throwaway Debian container. Nothing touches the real
# desktop: the container has its own Xvfb, and the "screen" is a tile grid
# the checker draws. The host's /dev/video10 (v4l2loopback) is passed in,
# so nothing else may be writing to it while this runs. To leave a running
# screen-cam alone, add a second loopback and name it:
#   v4l2loopback-ctl add -n "Screen Cam test" -x 1 /dev/video42
#   DEVICE=/dev/video42 scripts/e2e.sh; v4l2loopback-ctl delete /dev/video42
#
# Beside that run, two more containers check that the panel never reaches the
# camera while the frame moves, that annotating works and stays out of the
# camera, and that the editor window works. They need no device, but they do need a
# compositor: picom, and Muffin, which is Cinnamon's.
set -euo pipefail
cd "$(dirname "$0")/.."
DEV=${DEVICE:-/dev/video10}
OUT=$(mktemp -d)
trap 'rm -rf "$OUT"' EXIT
CGO_ENABLED=0 go build -o "$OUT/screen-cam" .
CGO_ENABLED=0 go build -tags e2e -o "$OUT/e2e" ./cmd/e2e
CGO_ENABLED=0 go test -c -o "$OUT/clipboard.test" ./internal/clipboard
CGO_ENABLED=0 go test -c -o "$OUT/xui.test" ./internal/xui
CGO_ENABLED=0 go test -c -o "$OUT/app.test" ./internal/app
if command -v fuser >/dev/null && fuser "$DEV" >/dev/null 2>&1; then
  echo "$DEV is in use (is screen-cam running?) — stop it first" >&2; exit 1
fi
# The packages go in an image, so only the first run waits for them.
printf 'FROM debian:13\nRUN apt-get update -qq && apt-get install -y -qq xvfb zenity xclip \\\n  picom muffin cinnamon-settings-daemon dbus libgl1-mesa-dri\n' >"$OUT/Dockerfile"
sg docker -c "docker build -q -t screen-cam-e2e - <$OUT/Dockerfile" >/dev/null
compositor() { # name, command
  sg docker -c "docker run --rm -v $OUT:/work screen-cam-e2e bash -c '
    Xvfb :99 -noreset +extension GLX -screen 0 2560x1440x24 >/dev/null 2>&1 &
    sleep 2
    export DISPLAY=:99
    $2 >/tmp/log 2>&1 & C=\$!
    sleep 5
    # Without a compositor the check passes whatever the app does.
    kill -0 \$C || { cat /tmp/log; exit 1; }
    SCREEN_CAM_TEST_DISPLAY=:99 PANEL_TEST_COMPOSITOR=1 /work/app.test -test.v -test.run \"TestPanelNeverReachesTheCamera|TestAnnotate|TestEditor|TestDialogs|TestSaving|TestWindowAsks|TestMarkup\" && kill -0 \$C
  '" >"$OUT/$1.log" 2>&1
}
compositor picom "picom --backend xrender --config /dev/null" & PICOM=$!
compositor muffin "dbus-run-session muffin --x11 --sm-disable" & MUFFIN=$!
STATUS=0
sg docker -c "docker run --rm --device $DEV -v $OUT:/work screen-cam-e2e bash -c '
  Xvfb :99 -noreset -screen 0 2560x1440x24 >/dev/null 2>&1 &
  sleep 2
  DISPLAY=:99 SCREEN_CAM_TEST_DISPLAY=:99 /work/clipboard.test 2>/dev/null || { echo FAIL clipboard tests; exit 1; }
  DISPLAY=:99 SCREEN_CAM_TEST_DISPLAY=:99 /work/xui.test 2>/dev/null || { echo FAIL drag and select tests; exit 1; }
  DISPLAY=:99 SCREEN_CAM_TEST_DISPLAY=:99 /work/app.test 2>/dev/null || { echo FAIL frame and presets after selecting; exit 1; }
  DISPLAY=:99 DEVICE=$DEV /work/e2e /work/screen-cam
'" || STATUS=1
for c in picom:$PICOM muffin:$MUFFIN; do
  if wait "${c#*:}"; then
    echo "PASS  the camera never sees the panel or the editor, and the editor window works (${c%:*})"
  else
    echo "FAIL  the camera never sees the panel or the editor, and the editor window works (${c%:*})"; tail -20 "$OUT/${c%:*}.log"; STATUS=1
  fi
done
exit $STATUS
