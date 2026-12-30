#!/bin/sh
# Runs in the build container only: vendor system -> our image.
set -eu
[ -e /.dockerenv ] && [ -e /vendor.tar.zst ] && [ ! -e /work ] || { echo "run image/build.sh instead" >&2; exit 1; }
R=/work; EPOCH=1798588800; UUID=5b0f6a4e-6a0c-4d0b-9f0e-0c1f5d1ce0f5
SIZE=5637144576 # exactly the rootfs partition
# Left out: device nodes, vendor demos, and traces of the unit that the copy came from
mkdir $R; zstd -dc /vendor.tar.zst | tar -C $R -xpf - --xattrs --xattrs-include='*' --numeric-owner --wildcards \
  --exclude='./dev/*' --exclude='./proc/*' --exclude='./sys/*' --exclude='./run/*' --exclude='./tmp/*' --exclude='./var/tmp/*' \
  --exclude='./opt/*' --exclude='./root/*' --exclude='./f/*' --exclude='./var/www/*' --exclude='./var/lib/docker/*' --exclude='./var/lib/containerd/*' \
  --exclude='./var/lib/NetworkManager/*' --exclude='./var/lib/bluetooth/*' --exclude='./var/lib/thread/*' --exclude='./var/lib/dhcp/*' \
  --exclude='./var/lib/systemd/random-seed' --exclude='./var/lib/systemd/timesync/*' --exclude='./var/lib/dbus/machine-id' --exclude='./var/log/journal/*' \
  --exclude='./etc/ssh/ssh_host_*' --exclude='./etc/NetworkManager/system-connections/*' --exclude='./etc/adjtime'

# Wi-Fi passwords of that unit; none may be left at the end
{ grep -rhE "^[[:space:]]*psk=" $R/etc/wpa_supplicant $R/etc/backconfig
  grep -rhE "^wpa_passphrase=" $R/etc/hostapd $R/etc/backconfig
  grep -rhE "option key " $R/etc/config/wireless $R/etc/backconfig | sed 's/.*option key */=/'
} 2>/dev/null | cut -d= -f2- | tr -d "\"'" | awk 'length>=8 && $0!="12345678"' | sort -u > /tmp/leaks # 12345678: the vendor's default, also in unrelated files

mknod -m 666 $R/dev/null c 1 3; mknod -m 600 $R/dev/console c 5 1
printf '#!/bin/sh\nexit 101\n' > $R/usr/sbin/policy-rc.d; chmod 755 $R/usr/sbin/policy-rc.d
pk="docker.io docker-compose containerd python3-docker python3-dockerpty lighttpd lighttpd-mod-deflate lighttpd-mod-openssl hostapd dnsmasq isc-dhcp-server nodejs sane-airscan sane-utils"
DEBIAN_FRONTEND=noninteractive chroot $R dpkg --purge --force-depends $pk > /tmp/purge.log 2>&1 || { tail -20 /tmp/purge.log; exit 1; }
rm "${R:?}/usr/sbin/policy-rc.d"
for f in factory_restore.sh restore.sh backup.sh battery_protector.sh eventd ds_reapp.sh chirpstack-up.sh; do rm -f "${R:?}/usr/bin/$f"; done
find "${R:?}/var/log" "${R:?}/var/backups" "${R:?}/var/cache" -type f -delete
rm -rf "${R:?}/etc/backconfig" "${R:?}/etc/hostapd" # the vendor's copies of its settings
rm -f "${R:?}/etc/config/wireless" "${R:?}"/etc/wpa_supplicant/*.conf "${R:?}/etc/ppp/resolv.conf" "${R:?}/etc/systemd/network/21-ap.network" "${R:?}/etc/systemd/network/21-sta.network"
rm -f "${R:?}/etc/systemd/system/NetworkManager.service" "${R:?}/etc/systemd/system/wpa_supplicant.service" # these masked them
for u in zigbee2mqtt zwave-js-ui dusun_startup; do
  find "${R:?}/etc/systemd/system" "${R:?}/usr/lib/systemd/system" -name "$u.service" -delete
done
: > $R/etc/machine-id; ln -s /etc/machine-id $R/var/lib/dbus/machine-id
echo gateway > $R/etc/hostname

# Our system
tar -C $R -xf /in/overlay.tar --no-same-owner --no-overwrite-dir --keep-directory-symlink
chown -R root:root $R/etc/sudoers.d $R/etc/NetworkManager
chmod 600 $R/etc/NetworkManager/system-connections/*
chmod 755 $R/etc/rc.local $R/usr/local/sbin/*
install -m 755 /in/gatewayd $R/usr/local/bin/gatewayd
mkdir -p $R/etc/gateway $R/f; install -d -m 700 $R/var/lib/gatewayd
echo "$VERSION" > $R/etc/gateway/version
if [ -e /in/product.json ]; then
  install -m 644 /in/product.json $R/etc/gateway/product.json
  chroot $R /usr/local/bin/gatewayd -check-product
  install -m 600 /in/setup-key $R/var/lib/gatewayd/setup-key
fi

sc() { o=$(chroot $R systemctl "$@" 2>&1) || { echo "systemctl $*: $o"; exit 1; }; }
sc enable NetworkManager ModemManager gatewayd gateway-firewall gateway-firstboot
sc disable apt-daily.timer apt-daily-upgrade.timer wpa_supplicant@wlan0.service
sc mask systemd-networkd-wait-online.service
for t in iptables ip6tables; do chroot $R update-alternatives --set $t /usr/sbin/$t-legacy >/dev/null; done

# No password works. Development images allow one SSH key; others do not start SSH
chroot $R usermod -p '*' root
if [ -e /in/dev.pub ]; then
  touch $R/etc/gateway/development; install -d -m 700 $R/root/.ssh; install -m 600 /in/dev.pub $R/root/.ssh/authorized_keys
  sc enable ssh
else
  sc disable ssh; sc mask ssh.socket
fi

# The product's own programs
if [ -d /in/payload ]; then
  if [ -e /in/payload/debs.tar ]; then
    mkdir $R/tmp/debs; tar -C $R/tmp/debs -xf /in/payload/debs.tar
    chroot $R sh -c 'dpkg -i /tmp/debs/*.deb' > /tmp/debs.log 2>&1 || { tail -20 /tmp/debs.log; exit 1; }
    rm -r "${R:?}/tmp/debs"
  fi
  [ ! -e /in/payload/rootfs.tar ] || tar -C $R -xf /in/payload/rootfs.tar --no-same-owner --no-overwrite-dir --keep-directory-symlink
  [ ! -e /in/payload/customize.sh ] || (. /in/payload/customize.sh)
fi

# Checks
fail=0
for b in cpcd bt_host_cpc_hci_bridge bflash hciattach hcitool mmcli nmcli i2cset ipset otbr-agent ot-ctl gatewayd ssh-keygen; do
  p=$(chroot $R sh -c "PATH=/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin; command -v $b") || { echo "missing program: $b"; fail=1; continue; }
  if chroot $R ldd "$p" 2>/dev/null | grep "not found"; then echo "  needed by $b"; fail=1; fi
done
echo "checking for $(wc -l < /tmp/leaks) Wi-Fi passwords of the copied unit"
if [ -s /tmp/leaks ] && grep -rlIFf /tmp/leaks $R/etc $R/root $R/var $R/usr/local $R/home; then echo "^ still holds a Wi-Fi password"; fail=1; fi
if grep -rlIE "PRIVATE KEY-----" $R/etc $R/root $R/var $R/usr/local $R/home; then echo "^ holds a private key"; fail=1; fi
[ $fail = 0 ] || exit 1

find "${R:?}/var/log" "${R:?}/var/cache" -type f -delete # written by the steps above
find $R -newermt @$EPOCH -exec touch -h -d @$EPOCH {} +
chroot $R dpkg-query -W -f '${Package}\t${Version}\n' > "/out/$NAME.packages.txt"
(cd $R && find . -xdev -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum; find . -xdev ! -type f -printf '%y %m %U:%G %p %l\n' | LC_ALL=C sort) > "/out/$NAME.files.txt"
# from a sorted archive, so that the same content always gives the same image
LC_ALL=C tar -C $R --sort=name --format=pax --pax-option=delete=atime,delete=ctime,exthdr.name=%d/PaxHeaders/%f --xattrs --xattrs-include='*' --numeric-owner -cf /tmp/root.tar .
export LC_ALL=C.UTF-8 SOURCE_DATE_EPOCH=$EPOCH E2FSPROGS_FAKE_TIME=$EPOCH
mke2fs -q -t ext4 -O ^orphan_file,^metadata_csum_seed -I 256 -b 4096 -L rootfs -U $UUID -E hash_seed=$UUID,lazy_itable_init=0,lazy_journal_init=0 -m 1 -d /tmp/root.tar /tmp/root.img $((SIZE / 1024))k
debugfs -R "ea_get /usr/bin/ping security.capability" /tmp/root.img 2>/dev/null | grep -q capability || { echo "file capabilities were lost"; exit 1; }
e2fsck -fn /tmp/root.img >/tmp/fsck.log 2>&1 || { cat /tmp/fsck.log; exit 1; }
sha256sum /tmp/root.img | cut -d' ' -f1 > "/out/$NAME.sha256"
zstd -q -f -T0 -6 --sparse /tmp/root.img -o "/out/$NAME.img.zst"; chmod 600 "/out/$NAME.img.zst"
echo "$NAME: system $(du -sh $R | cut -f1), file $(du -h "/out/$NAME.img.zst" | cut -f1), sha256 $(cut -c1-16 "/out/$NAME.sha256")"
