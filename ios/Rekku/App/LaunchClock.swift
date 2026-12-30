import Foundation

/// The time since the app launch, for logs. A `static let` gets its value at its first use, so
/// `RekkuApp` must read `launch` at the start.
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
