import Foundation

/// Coordinates a bounded settle window (`100ms`) after a clipboard paste so
/// rapid back-to-back pastes never overwrite the clipboard before an
/// asynchronous target app (Chromium, Electron, browsers) reads the first one,
/// while single pastes return immediately with zero settle delay.
public final class PasteSettleGate {
    public static let defaultWindow: TimeInterval = 0.100

    private let lock = NSLock()
    private let window: TimeInterval
    private var lastPostedAt: Date?

    public init(window: TimeInterval = defaultWindow) {
        self.window = window
    }

    public func posted(at time: Date = Date()) {
        lock.lock()
        lastPostedAt = time
        lock.unlock()
    }

    public func remaining(at now: Date = Date()) -> TimeInterval {
        lock.lock()
        let posted = lastPostedAt
        lock.unlock()
        guard let posted else { return 0 }
        let deadline = posted.addingTimeInterval(window)
        return max(0, deadline.timeIntervalSince(now))
    }

    @discardableResult
    public func waitIfNeeded(now: Date = Date(), sleep: (TimeInterval) -> Void = { Thread.sleep(forTimeInterval: $0) }) -> TimeInterval {
        let rem = remaining(at: now)
        if rem > 0 {
            sleep(rem)
        }
        return rem
    }
}
