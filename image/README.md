# System image

Builds the root partition of a gateway from the vendor's system plus `device/rootfs`, `gatewayd` and, optionally, a product.
The same input always gives the same image, byte for byte. Needs Docker and Go; takes about a minute.

    image/build.sh                        # base only
    image/build.sh -p ../my-product      # product image for real use
    image/build.sh -p ../my-product -d ~/.ssh/key.pub   # development: SSH with this key, USB debugging

Results are in `image/out/`: the image, its SHA-256, the package list and a list of all files.
**A product image contains the product's setup key. Never publish it.**

## Input
The vendor's system is not in git. It is a tar of the root file system of a DSGW-210, packed with zstd. `vendor.sha256` says which copy is expected; `VENDOR=path` points to it.

## What the build changes
- Removes vendor demos, Docker, the web server, access point, DHCP server, Zigbee and Z-Wave programs, factory restore and button service
- Removes everything that belongs to the unit the copy came from, and stops if a Wi-Fi password or private key is left
- No password works. Only development images have SSH and USB debugging. The others can only be set up with the app or the web page
- Automatic Debian updates are off; updates are to come with new images

At its first start each gateway makes its own name, SSH keys, certificate, PIN and Thread network, and formats the data partition if it is empty.

## Programs of a product
If the product has an executable `image/payload.sh`, the build calls it with an empty folder. It may put there:
`debs.tar` (Debian packages to install), `rootfs.tar` (files) and `customize.sh` (sourced last, with the system in `$R` and `sc` for systemctl).

## Trying an image without installing it
Put the unpacked image on a development gateway as `/f/trial.img` and run `try-on-router.sh <sha256>` there, then restart.
The image runs once. The next start, also after a crash or power cut, is the installed system. A trial ends after 20 minutes.

## Installing it permanently
`install-usb.sh IMAGE.img.zst SERIAL` writes it over USB-C, also to a unit as Dusun ships it. Tested on a spare unit on 2026-12-30. The full steps are in the product's `INSTALL.md`.

## Not done yet
- A way into flash mode for units with a real-use image, which have no SSH or USB debugging
- Signed updates over the network. The one-time start above is the basis: start the new system once, keep it only if it works
- Security updates: the packages are as old as the vendor's system
