# Microsoft WebView2 Native Header

- NuGet package: `Microsoft.Web.WebView2` `1.0.4402.50`
- Package SHA-256: `ce932a5fc2e49a050839434eec3d31f8ff0b7cb8e2ffcc79cb541b256f4b1f2b`
- License: BSD 3-Clause (see `LICENSE.txt` in this directory)

Only the C/COM header (`WebView2.h`) and license notice are tracked in git so that
`go vet -tags desktop ./...` and `go test -tags desktop ./...` work out of the box on Windows.
Architecture-specific `WebView2Loader.dll` binaries are never committed; they are downloaded and
SHA-256 verified at build/package time by `scripts/fetch-bundled-assets.sh`.
