#!/bin/sh
# Runs on a gateway: starts /f/trial.img once. Every later start, also after a crash
# or a power cut, is the installed system again. The trial ends itself after 20 minutes.
set -eu
# $1: SHA-256 of the image, or "used" to start one again that an earlier trial has changed
[ -s /f/trial.img ] && [ "$1" = used ] || [ "$(sha256sum < /f/trial.img | cut -d' ' -f1)" = "$1" ] || { echo "/f/trial.img is missing or damaged" >&2; exit 1; }
[ "$(readlink /usr/sbin/init)" = /lib/systemd/systemd ] || { echo "unexpected /usr/sbin/init" >&2; exit 1; }
zcat /proc/config.gz | grep -q '^CONFIG_DEVTMPFS_MOUNT=y' || { echo "no /dev at start" >&2; exit 1; }
cat > /usr/sbin/init.trial <<'I'
#!/bin/sh
PATH=/usr/sbin:/usr/bin:/sbin:/bin
# first of all, make the next start a normal one
ln -s /lib/systemd/systemd /usr/sbin/init.normal && mv -T /usr/sbin/init.normal /usr/sbin/init && sync
if [ "$(readlink /usr/sbin/init)" = /lib/systemd/systemd ]; then
  mkdir -p /f /mnt/trial
  i=0; while [ ! -b /dev/mmcblk2p8 ] && [ $i -lt 10 ]; do sleep 1; i=$((i+1)); done
  if mount /dev/mmcblk2p8 /f && l=$(losetup -f --show /f/trial.img) && mount "$l" /mnt/trial && [ -x /mnt/trial/usr/lib/systemd/systemd ]; then
    mkdir -p /mnt/trial/mnt/installed
    d=/mnt/trial/etc/systemd/system
    printf '[Unit]\nDescription=End of the trial\n[Timer]\nOnBootSec=20min\n' > $d/trial-end.timer
    printf '[Service]\nType=oneshot\nExecStart=/usr/bin/systemctl reboot\n' > $d/trial-end.service
    mkdir -p $d/timers.target.wants; ln -sf ../trial-end.timer $d/timers.target.wants/trial-end.timer
    mount --move /dev /mnt/trial/dev
    cd /mnt/trial && pivot_root . mnt/installed && exec chroot . /lib/systemd/systemd
    mount --move /mnt/trial/dev /dev; cd /
  fi
fi
exec /lib/systemd/systemd
I
chmod 755 /usr/sbin/init.trial; sh -n /usr/sbin/init.trial
sync; mv -T /usr/sbin/init.trial /usr/sbin/init; sync
echo "the next start is a trial"
