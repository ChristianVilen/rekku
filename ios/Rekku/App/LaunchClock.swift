import Foundation

/// Monotonic clock anchored at app launch for startup and foreground timing logs.
enum LaunchClock {
  static let launch = ContinuousClock.now

  static func elapsedMilliseconds() -> Int {
    milliseconds(in: ContinuousClock.now - launch)
  }

  static func milliseconds(in duration: Duration) -> Int {
    let (seconds, attoseconds) = duration.components
    return Int(seconds * 1_000 + attoseconds / 1_000_000_000_000_000)
  }
}
