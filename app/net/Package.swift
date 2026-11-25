// swift-tools-version:5.9
// The roostnet package's Swift, for iOS and macOS: the Asuka CLI builds it
// with the apps that import the package (asuka native).
//
// Why this file has to exist at all (docs/M262-R2.md): Asuka v0.2.12's macOS
// host is Swift, and `nativegen.HasPlatform(dir, "swift")` is nothing but
// `exists(dir/Package.swift)` (internal/nativegen/generate.go:36). Without it
// `nativeFor(app, "macos")` (cmd/asuka/native.go:105) skips the package, its
// Swift never joins the app, and every read the window makes answers
// "unsupported: no Swift roostnet" — even though the C in desktop/ compiles
// fine on Linux. On macOS a package's Swift runs; its C doesn't
// (docs/native.md).
//
// Unlike the store package there is nothing to link: the Swift below is
// URLSession, which is in Foundation, so this Package.swift has no `[linux]
// libraries` counterpart to mirror.
import PackageDescription

let package = Package(
    name: "RoostnetNative",
    platforms: [.iOS("16.0"), .macOS("11.0")],
    products: [.library(name: "RoostnetNative", targets: ["RoostnetNative"])],
    dependencies: [
        .package(url: "https://github.com/egoist/asuka", from: "0.1.0"),
    ],
    targets: [
        .target(name: "RoostnetNative", dependencies: [.product(name: "Asuka", package: "asuka")], path: "swift"),
    ]
)
