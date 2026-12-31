set -u
apt-get update -qq >/dev/null 2>&1; apt-get install -y -qq curl procps >/dev/null 2>&1
useradd -m u; cd /home/u
r() { su u -c "cd ~; SCREEN_CAM_RELEASES=$1 sh /t/install.sh $2" 2>&1 < /dev/null; echo "[exit $?]"; }
P=0; F=0; ok(){ if eval "$2"; then echo "PASS $1"; P=$((P+1)); else echo "FAIL $1"; F=$((F+1)); fi; }
echo "== fresh"; out=$(r file:///t/rel ""); echo "$out"
ok "fresh exits 0" 'echo "$out" | grep -q "\[exit 0\]"'
ok "binary runs" '[ "$(su u -c "~/.local/bin/screen-cam --version")" = "screen-cam v0.2.0-test" ]'
ok "menu entry" 'grep -q "Exec=/home/u/.local/bin/screen-cam" /home/u/.local/share/applications/screen-cam.desktop'
ok "autostart" '[ -f /home/u/.config/autostart/screen-cam.desktop ]'
ok "camera hint without sudo" 'echo "$out" | grep -q "modprobe v4l2loopback"'
ok "PATH note" 'echo "$out" | grep -q "not on your PATH"'
echo "== rerun"; out=$(r file:///t/rel ""); ok "rerun exits 0" 'echo "$out" | grep -q "\[exit 0\]"'
echo "== pinned"; out=$(r file:///t/rel "--version v0.2.0-test --no-camera-module"); ok "pinned exits 0" 'echo "$out" | grep -q "\[exit 0\]"'
ok "no-camera-module skips" '! echo "$out" | grep -q "isn.t set up"'
echo "== missing tag"; out=$(r file:///t/rel "--version v9.9.9"); echo "$out" | tail -2; ok "missing tag fails clearly" 'echo "$out" | grep -q "no published release for v9.9.9"'
echo "== open with"; apt-get install -y -qq libglib2.0-bin desktop-file-utils xdg-utils >/dev/null 2>&1
su u -c "sh /t/install.sh --uninstall" >/dev/null 2>&1; mkdir -p /usr/share/applications
printf '[Desktop Entry]\nType=Application\nName=Old Viewer\nExec=cat %%f\nMimeType=image/png;image/jpeg;\n' > /usr/share/applications/oldviewer.desktop
update-desktop-database -q /usr/share/applications
out=$(r file:///t/rel "--no-camera-module")
E=/home/u/.local/share/applications/screen-cam-edit.desktop
ok "open with entry" 'desktop-file-validate $E && grep -q "Exec=/home/u/.local/bin/screen-cam edit %F" $E'
ok "file managers list it" 'su u -c "gio mime image/webp" | grep -q screen-cam-edit.desktop'
ok "the image viewer stays the default" 'su u -c "gio mime image/png" | head -1 | grep -q oldviewer.desktop && [ "$(su u -c "xdg-mime query default image/jpeg")" = oldviewer.desktop ]'
# Any write in that folder makes the desktop load every application again.
A=/home/u/.local/share/applications
state() { stat -c '%n %i %y %z' $A $A/* /home/u/.config/autostart/*; }
before=$(state); sleep 0.1; out=$(r file:///t/rel "--no-camera-module --no-start")
ok "installing again leaves the entries alone" 'echo "$out" | grep -q "\[exit 0\]" && [ "$before" = "$(state)" ]'
for f in $A/screen-cam.desktop $E /home/u/.config/autostart/screen-cam.desktop; do sed -i "s/^Name=.*/Name=Old/" $f; done; rm $A/mimeinfo.cache
out=$(r file:///t/rel "--no-camera-module --no-start")
ok "but brings old ones up to date" '! grep -q "Name=Old" $A/screen-cam.desktop $E /home/u/.config/autostart/screen-cam.desktop && grep -q screen-cam-edit $A/mimeinfo.cache'
rm $A/mimeinfo.cache; out=$(r file:///t/rel "--no-camera-module --no-start")
ok "and lists them again if the index is gone" 'su u -c "gio mime image/webp" | grep -q screen-cam-edit.desktop && su u -c "gio mime image/png" | head -1 | grep -q oldviewer.desktop'
mkdir -p /srv/old/latest/download; for a in amd64 arm64; do printf '#!/bin/sh\necho "screen-cam v0.3.1"\n' > /srv/old/latest/download/screen-cam-linux-$a; done
(cd /srv/old/latest/download && sha256sum screen-cam-linux-* > SHA256SUMS); chmod -R a+rX /srv
out=$(r file:///srv/old "--no-camera-module --no-start"); ok "going back to a release that can't edit removes it" 'echo "$out" | grep -q "\[exit 0\]" && [ ! -e $E ] && ! su u -c "gio mime image/webp" | grep -q screen-cam-edit'
su u -c "cp /t/rel/latest/download/screen-cam-linux-$(dpkg --print-architecture) ~/.local/bin/screen-cam && SCREEN_CAM_APPS=\$HOME/other/apps SCREEN_CAM_AUTOSTART=\$HOME/other/login XDG_DATA_HOME=\$HOME/none sh /t/install.sh --entries"
ok "the entries go where make install says" '[ -e /home/u/other/apps/screen-cam-edit.desktop ] && [ -e /home/u/other/apps/screen-cam.desktop ] && [ -e /home/u/other/login/screen-cam.desktop ] && [ ! -e $E ]'
out=$(r file:///t/rel "--no-camera-module --no-start")
echo "== uninstall"; out=$(r file:///t/rel "--uninstall"); ok "uninstall removes" '[ ! -e /home/u/.local/bin/screen-cam ] && [ ! -e /home/u/.config/autostart/screen-cam.desktop ] && [ ! -e $E ]'
echo "== tampered"; out=$(r file:///t/bad ""); echo "$out" | tail -2; ok "tampered refused" 'echo "$out" | grep -q "checksum mismatch"'
ok "tampered installs nothing" '[ ! -e /home/u/.local/bin/screen-cam ]'
echo "== wget only"; apt-get install -y -qq wget >/dev/null 2>&1; mv /usr/bin/curl /usr/bin/curl.off
mkdir -p /srv && cp -r /t/rel /srv/ && (cd /srv && python3 -m http.server 8999 >/dev/null 2>&1 &) ; sleep 1
if command -v python3 >/dev/null; then out=$(r http://127.0.0.1:8999/rel ""); ok "wget path" 'echo "$out" | grep -q "\[exit 0\]"'; else echo "SKIP wget (no python3 for a server)"; fi
echo "RESULT $P passed, $F failed"
