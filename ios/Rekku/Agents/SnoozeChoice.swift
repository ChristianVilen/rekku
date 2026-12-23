import Foundation

/// A time at which a snooze can end. The times are those of `presets` in Chasm's
/// `sidebar/menu.rs`.
struct SnoozeChoice: Equatable, Identifiable {
  enum Kind {
    case threeHours, thisEvening, tomorrow, nextMonday
  }

  let kind: Kind
  let until: Date
  /// The name with the time, for example "Tomorrow, 9:00".
  let title: String

  var id: Kind { kind }

  static func choices(now: Date, calendar: Calendar) -> [SnoozeChoice] {
    func time(day: Int, hour: Int) -> Date? {
      calendar.date(byAdding: .day, value: day, to: calendar.startOfDay(for: now))
        .flatMap { calendar.date(bySettingHour: hour, minute: 0, second: 0, of: $0) }
    }
    func choice(_ kind: Kind, _ until: Date?) -> SnoozeChoice? {
      until.map {
        SnoozeChoice(
          kind: kind, until: $0,
          title: "\(kind.name), \($0.formatted(timeStyle(calendar: calendar)))")
      }
    }

    let evening = time(day: 0, hour: 19).flatMap { $0.timeIntervalSince(now) > 3_600 ? $0 : nil }
    // 1 is Sunday, so Monday is 7 days after a Monday and 1 day after a Sunday.
    let daysToMonday = 7 - (calendar.component(.weekday, from: now) + 5) % 7
    return [
      choice(.threeHours, now.addingTimeInterval(3 * 3_600)),
      choice(.thisEvening, evening),
      choice(.tomorrow, time(day: 1, hour: 9)),
      daysToMonday > 1 ? choice(.nextMonday, time(day: daysToMonday, hour: 9)) : nil,
    ].compactMap(\.self)
  }

  /// The time in the format of the owner's region: with the weekday when it is not today, and with
  /// the date when it is more than a week away.
  static func timeText(_ date: Date, now: Date, calendar: Calendar) -> String {
    let time = timeStyle(calendar: calendar)
    if calendar.isDate(date, inSameDayAs: now) { return date.formatted(time) }
    let days = calendar.dateComponents([.day], from: now, to: date).day ?? 0
    return date.formatted(
      days < 7
        ? time.weekday(.abbreviated)
        : time.weekday(.abbreviated).day().month(.abbreviated))
  }

  private static func timeStyle(calendar: Calendar) -> Date.FormatStyle {
    Date.FormatStyle(calendar: calendar, timeZone: calendar.timeZone).hour().minute()
  }
}

extension SnoozeChoice.Kind {
  fileprivate var name: String {
    switch self {
    case .threeHours: String(localized: "In 3 hours")
    case .thisEvening: String(localized: "This evening")
    case .tomorrow: String(localized: "Tomorrow")
    case .nextMonday: String(localized: "Next Monday")
    }
  }
}
