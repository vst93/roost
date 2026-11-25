// swift-tools-version:5.9
// The rooststore package's Swift, for iOS and macOS: the Asuka CLI builds it
// with the apps that import the package (asuka native).
//
// Why this file has to exist at all (docs/M261-R1.md): Asuka v0.2.12's macOS
// host is Swift, and `nativegen.HasPlatform(dir, "swift")` is nothing but
// `exists(dir/Package.swift)` (internal/nativegen/generate.go:36). Without it
// `nativeFor(app, "macos")` (cmd/asuka/native.go:105) skips the package, its
// Swift never joins the app, and every Save answers
// "unsupported: no Swift rooststore: build the app with its packages' native
// code" — even though the C in desktop/ compiles fine on Linux. On macOS a
// package's Swift runs; its C doesn't (docs/native.md).
import PackageDescription

let package = Package(
    name: "RooststoreNative",
    platforms: [.iOS("16.0"), .macOS("11.0")],
    products: [.library(name: "RooststoreNative", targets: ["RooststoreNative"])],
    dependencies: [
        .package(url: "https://github.com/egoist/asuka", from: "0.1.0"),
    ],
    targets: [
        .target(name: "RooststoreNative", dependencies: [.product(name: "Asuka", package: "asuka")], path: "swift"),
    ]
)
