# Changelog

## [0.4.0](https://github.com/flubbes/revdeck/compare/v0.3.4...v0.4.0) (2027-01-02)


### ⚠ BREAKING CHANGES

* the binaries need macOS 15, or Linux with glibc 2.34, or newer; Alpine also needs gcompat

### Features

* rewrite Revdeck in Blood ([714fb05](https://github.com/flubbes/revdeck/commit/714fb055abd4d4558bc33bbcba59a8922f356e31))

## [0.3.4](https://github.com/flubbes/revdeck/compare/v0.3.3...v0.3.4) (2027-01-01)


### Bug Fixes

* **deps:** bump github.com/charmbracelet/x/ansi from 0.12.1 to 0.12.2 ([71b6670](https://github.com/flubbes/revdeck/commit/71b66708e469805a02f14c2f8b26bfb1388f427e))
* **deps:** update Go modules ([42446e6](https://github.com/flubbes/revdeck/commit/42446e6db806a77cf5550fb08579174a44ba1b4a))
* keep control characters from a server out of error messages ([08c70e7](https://github.com/flubbes/revdeck/commit/08c70e75139cf9a9b80fc98e81bcf8f0361a9cd9))
* **live:** keep the error when an earlier page opens late ([58dec7f](https://github.com/flubbes/revdeck/commit/58dec7f57b7efbb7e128e70e7ca503f30942446c))
* **live:** repair the board when the window grows while the list scrolls ([ca496f0](https://github.com/flubbes/revdeck/commit/ca496f044945fd0a374d7be0a69e493cb65a26f6))
* show every open pull request once when the list changes or the server hiccups ([e4950dc](https://github.com/flubbes/revdeck/commit/e4950dc59b08562dbd208fbf9e5cd78a0acd58ae))

## [0.3.3](https://github.com/flubbes/revdeck/compare/v0.3.2...v0.3.3) (2026-12-19)


### Bug Fixes

* **board:** do not count the author's own comments as a review ([90c003e](https://github.com/flubbes/revdeck/commit/90c003ee3bb561c6356b9cc59d810104d6a2bf45))
* **discovery:** skip repositories that cannot have pull requests ([bb1d9c0](https://github.com/flubbes/revdeck/commit/bb1d9c02f769c42cd9d4fc1b592f413076d6b42d))
* **github:** save API quota with conditional requests and name rate limits ([1a9568e](https://github.com/flubbes/revdeck/commit/1a9568e8a306ae6ec6da51e2bcadb5dfea57d09e))
* **live:** keep refreshing when discovery fails and ring only for new pull requests ([9b20ea8](https://github.com/flubbes/revdeck/commit/9b20ea86262a62ad0202a8e09dcc11e2cd46fc9b))
* **release:** ship third-party license notices with the binaries ([8f9001c](https://github.com/flubbes/revdeck/commit/8f9001c4b3d9d17ba2b4e7013d7d29b81dbd3cc3))

## [0.3.2](https://github.com/flubbes/revdeck/compare/v0.3.1...v0.3.2) (2026-12-19)


### Bug Fixes

* **clients:** allow loopback localhost HTTP URLs ([d3d10fc](https://github.com/flubbes/revdeck/commit/d3d10fcd4aa3c554967b61bdde8d190161c38f28))
* **tui:** strip control and format characters from output ([62b08ab](https://github.com/flubbes/revdeck/commit/62b08abb6e847aa2e132f99b69315f2725865b8a))

## [0.3.1](https://github.com/flubbes/revdeck/compare/v0.3.0...v0.3.1) (2026-12-19)


### Bug Fixes

* translate interface and docs to English ([f15676f](https://github.com/flubbes/revdeck/commit/f15676f38e88d69c08b36fe8f7a3befff43591fc))

## [0.3.0](https://github.com/flubbes/revdeck/compare/v0.2.0...v0.3.0) (2026-12-19)


### Features

* **tui:** chime when a new pull request appears ([fb8bca0](https://github.com/flubbes/revdeck/commit/fb8bca0268df9cf5dbf5b6a419dcaa95a370374c))

## [0.2.0](https://github.com/flubbes/revdeck/compare/v0.1.0...v0.2.0) (2026-12-19)

### Features

* **github:** add GitHub provider and CLI subcommands ([690e080](https://github.com/flubbes/revdeck/commit/690e0809081eff1e16d4f4ecf0694b42242f9d8f))
* **homebrew:** add formula and install instructions ([dd94a34](https://github.com/flubbes/revdeck/commit/dd94a34da0ecbd575f8ce26bd62ee267d70df7bd))

### Bug Fixes

* **cli:** report module version from build info ([dddde14](https://github.com/flubbes/revdeck/commit/dddde143205baddc269e736e6dc62c881b13d856))

## [0.1.0](https://github.com/flubbes/revdeck/tree/v0.1.0) (2026-12-19)

### Features

* introduce the initial Revdeck review board ([6e81437](https://github.com/flubbes/revdeck/commit/6e8143740998d32b6f1b874ec543f15a5b00f4d9))

### Bug Fixes

* **board:** follow pagination and distinguish stale approvals and change requests ([876bc24](https://github.com/flubbes/revdeck/commit/876bc240f5ff2d451ab54e8955c052f61d095403))
* **cli:** do not treat /dev/null as a terminal ([ebdd240](https://github.com/flubbes/revdeck/commit/ebdd240541f676fadbea128dd2ccd740e1bd545c))
* **cli:** use terminal width for one-shot output ([3e49c6a](https://github.com/flubbes/revdeck/commit/3e49c6a69450caa0e8aa33bfabb5c6a7a09623bf))
* **forgejo:** sanitize terminal controls in error messages ([5583e75](https://github.com/flubbes/revdeck/commit/5583e758c59a1755b8314527e9c42d318d34035a))
* **security:** isolate Forgejo credentials and validate browser targets ([ef8efef](https://github.com/flubbes/revdeck/commit/ef8efef97d098f66d648f27ad9a4938c78ae1c57))
* **tui:** refresh repository membership and preserve live board context ([195e7d8](https://github.com/flubbes/revdeck/commit/195e7d81a0834ea77b243305841ee9967f5a9557))

### Performance Improvements

* **board:** fetch pull requests concurrently per repository ([1d51a86](https://github.com/flubbes/revdeck/commit/1d51a8648c7e8ea61a067d2af14cdc721aeede6d))
