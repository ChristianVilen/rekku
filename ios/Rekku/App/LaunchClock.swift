import Foundation

/// Monotonic clock anchored at app launch for startup and foreground timing logs.
enum LaunchClock {
  static let launch = ContinuousClock.now

  static func elapsedMilliseconds() -> Int {
    let (seconds, attoseconds) = (ContinuousClock.now - launch).components
    return Int(seconds * 1_000 + attoseconds / 1_000_000_000_000_000)
  }
}
