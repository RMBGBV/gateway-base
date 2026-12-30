# One base, separate products

    gateway-base            shared with everybody who builds on it
      gatewayd/             connection, setup, battery, ring, Thread, updates
      app/                  setup app; shows the settings of any product
      device/, image/       system files and the image build
          |
          |  versioned releases, e.g. base 1.4.0
          v
    gateway-<product A>     shared with party A only
    gateway-<product B>     shared with party B only
      base.version          the base release this product uses
      product.json          name, defaults and extra settings
      service/              the product's own program, e.g. collect and send data
      deploy/               installs the product on a gateway that runs the base

## Rules
1. The base never names a product. If something is useful to both, it moves to the base.
2. Products do not copy or change base code. They use a release and add files.
3. Each product pins a base version and upgrades when it has tested it. Improvements reach both without surprises.
4. Secrets are in no repo. Each product has its own setup key, so one party cannot set up the other's gateways.
   An app build can hold several keys: a partner's build has one, the maintainer's has all.

## How a product adds to the base
| Need | Where |
|---|---|
| Other defaults, e.g. Ethernet and Thread on | `product.json`, `defaults` |
| Extra settings in the app | `product.json`, `fields`: `text`, `choice`, `bleDevice` |
| Own logic | a separate systemd service in the product repo |
| Reading settings | `/var/lib/gatewayd/config.json`, `fields` |

`product.json` is installed as `/etc/gateway/product.json`. See `gatewayd/testdata/product.json` for an example.
No app change is needed for a new field.

A product service crashing or being updated does not affect connection or setup, which run in `gatewayd`.

## Still to build in the base
- Signed updates with a way back
- A local interface for product services: connection state, stored sending when offline, own ring signals. Until then they read the config file
