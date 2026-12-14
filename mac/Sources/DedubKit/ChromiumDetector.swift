import Foundation

/// Identifies Chromium builds whose macOS pasteboard watcher races synthetic
/// Cmd-V events and drops clipboard pastes (major version >= 155, including
/// Helium 159+). Scans `Contents/Frameworks/*Framework.framework/Versions/*`
/// once per `(pid, bundleURL)` so steady-state pastes pay no disk cost.
public final class ChromiumDetector {
    private let lock = NSLock()
    private var cachedKey: CacheKey?
    private var cachedResult = false

    private struct CacheKey: Equatable {
        let pid: Int32
        let bundleURL: URL
    }

    public init() {}

    /// Returns true if the Chromium major version in `bundleURL` requires
    /// synthetic UTF-16 typing instead of clipboard Cmd-V.
    public func requiresBurstTyping(pid: Int32, bundleURL: URL?) -> Bool {
        guard let bundleURL else { return false }
        let key = CacheKey(pid: pid, bundleURL: bundleURL)
        lock.lock()
        if let cachedKey, cachedKey == key {
            let result = cachedResult
            lock.unlock()
            return result
        }
        lock.unlock()

        let detected = Self.hasRaceProneChromiumFramework(in: bundleURL)

        lock.lock()
        cachedKey = key
        cachedResult = detected
        lock.unlock()
        return detected
    }

    /// Scans `bundleURL/Contents/Frameworks/*Framework.framework/Versions/*`
    /// for Chromium major versions >= 155.
    public static func hasRaceProneChromiumFramework(in bundleURL: URL) -> Bool {
        let frameworksDir = bundleURL.appendingPathComponent("Contents/Frameworks", isDirectory: true)
        let fm = FileManager.default
        guard let entries = try? fm.contentsOfDirectory(
            at: frameworksDir,
            includingPropertiesForKeys: nil,
            options: [.skipsHiddenFiles]
        ) else {
            return false
        }

        for entry in entries {
            let name = entry.lastPathComponent
            guard name.hasSuffix("Framework.framework") else { continue }
            let versionsDir = entry.appendingPathComponent("Versions", isDirectory: true)
            guard let versions = try? fm.contentsOfDirectory(
                at: versionsDir,
                includingPropertiesForKeys: nil,
                options: [.skipsHiddenFiles]
            ) else {
                continue
            }
            for verDir in versions {
                if let major = parseMajorVersion(verDir.lastPathComponent), major >= 155 {
                    return true
                }
            }
        }
        return false
    }

    /// Parses leading integer major version from version strings such as
    /// `"156.0.8078.48"` or `"159.0.8154.58"`. Returns nil for `"Current"`.
    public static func parseMajorVersion(_ versionString: String) -> Int? {
        guard let first = versionString.split(separator: ".", maxSplits: 1).first,
              !first.isEmpty,
              first.allSatisfy(\.isNumber)
        else {
            return nil
        }
        return Int(first)
    }
}
