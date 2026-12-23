import Foundation

/// The time since `start` in its largest unit, very short: "now", "2m", "3h", "4d". The system
/// updates a `Text` with this format, so the view needs no timer.
struct ShortAge: DiscreteFormatStyle {
  let start: Date

  private static let minute: TimeInterval = 60
  private static let hour: TimeInterval = 3_600
  private static let day: TimeInterval = 86_400

  func format(_ date: Date) -> String {
    let age = max(0, date.timeIntervalSince(start))
    return switch age {
    case ..<Self.minute: String(localized: "now")
    case ..<Self.hour: String(localized: "\(Int(age / Self.minute))m")
    case ..<Self.day: String(localized: "\(Int(age / Self.hour))h")
    default: String(localized: "\(Int(age / Self.day))d")
    }
  }

  func discreteInput(after date: Date) -> Date? {
    let age = max(0, date.timeIntervalSince(start))
    let unit = Self.unit(of: age)
    return start.addingTimeInterval(((age / unit).rounded(.down) + 1) * unit)
  }

  func discreteInput(before date: Date) -> Date? {
    let age = date.timeIntervalSince(start)
    guard age >= Self.minute else { return nil }
    let unit = Self.unit(of: age)
    let stepStart = start.addingTimeInterval((age / unit).rounded(.down) * unit)
    return Date(timeIntervalSinceReferenceDate: stepStart.timeIntervalSinceReferenceDate.nextDown)
  }

  private static func unit(of age: TimeInterval) -> TimeInterval {
    age < hour ? minute : age < day ? hour : day
  }
}
