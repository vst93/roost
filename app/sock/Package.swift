// swift-tools-version:5.9
// The roostsock package's Swift, for iOS and macOS: the Asuka CLI builds it
// with the apps that import the package (asuka native).
//
// Why this file has to exist at all (docs/M263-R3.md): Asuka v0.2.12's macOS
// host is Swift, and `nativegen.HasPlatform(dir, "swift")` is nothing but
// `exists(dir/Package.swift)` (internal/nativegen/generate.go:36). Without it
// `nativeFor(app, "macos")` (cmd/asuka/native.go:105) skips the package, its
// Swift never joins the app, and the herdr channel answers
// "unsupported: no Swift roostsock" — even though the C in desktop/ compiles
// fine on Linux. On macOS a package's Swift runs; its C doesn't
// (docs/native.md).
//
// Nothing to link: the Swift below is Foundation's own sockets, so there is no
// `[linux] libraries` counterpart in asuka.toml to mirror (asuka.toml has no
// section at all).
import PackageDescription

let package = Package(
    name: "RoostsockNative",
    platforms: [.iOS("16.0"), .macOS("11.0")],
    products: [.library(name: "RoostsockNative", targets: ["RoostsockNative"])],
    dependencies: [
        .package(url: "https://github.com/egoist/asuka", from: "0.1.0"),
    ],
    targets: [
        .target(name: "RoostsockNative", dependencies: [.product(name: "Asuka", package: "asuka")], path: "swift"),
    ]
)
