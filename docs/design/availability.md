# When people can play

## How it works

- **Availability belongs to the person, not to a group**: every group they
  are in sees the same (`internal/availability`).
- **Spans on calendar days**, in minutes after midnight in Vienna, on a
  30-minute grid from 6:00 (360) to 24:00 (1440), for today and the 27
  days after it (`GET /api/v1/availability` says the window). As many
  spans a day as one likes; `PUT /api/v1/availability/days/{day}`
  replaces a day's, and overlapping or touching spans become one. A day
  with no spans means "can't" (Seb, 2026-10-28).
- **Three kinds of day**: with spans; **declined** ("Passt nicht",
  `{"spans": [], "declined": true}`, table `availability_declined`,
  migration 0008), which someone has thought about and does not suit;
  and **open**, with neither, not thought about yet. Both declined and
  open mean "can't" for the fits, but only an open day makes someone
  worth asking in a near miss (`games.md`). Spans with `declined` answer
  400 `invalid-spans`; spans replace a decline, and neither opens the day
  again (Seb, 2026-10-29: "einfacher den Überblick zu behalten").
  `daysEntered` on a group's members counts both kinds of entered day.
- **"Wie meistens"**: spans per weekday (`PUT
  /api/v1/availability/templates`, 1 Monday to 7 Sunday), which the app
  offers for open days; it never fills days by itself, and never a
  declined one (Seb, 2026-11-04: rather a reminder on Sundays, `notify.md`).
- **Where one drives to**: venue ids from `venues.json` (`PUT
  /api/v1/availability/venues`); none chosen means every venue. An id
  that is not a venue answers 400 `unknown-venue`. The app asks on Mehr,
  "Deine Plätze", as chips under the rows; Wann kann ich? only names
  them in a line under the days, "Deine Plätze: … · Ändern", which leads
  there (Seb, 2026-10-30: "Vielleicht reicht ein Link"). Plätze shows
  only the chosen venues too (`slots.md`), and so do the fits the person
  asks for, Wann passt es? (`games.md`; Seb, 2026-12-06).
- **In the app** (`services/app/src/availability`, `/availability`, "Wann
  kann ich?", named as its tab since 2026-11-06; on a phone a tab of its own after Spielen,
  then Plätze and Mehr, Seb 2026-10-29/30; on a wide screen the same order): the 28 days (four weeks, Seb 2026-12-06; 14 until then) as rows, each a line from 6 to 24 with its
  spans filled in. A row opens an editor (on a phone the app's sheet, `platform.md`, wider in
  its row; closing it saves nothing; Seb, 2026-10-29/30). On top, two
  chips that save at a tap and close (Seb, 2026-11-04): "Passt nicht"
  declines the day, "Wie meistens: …" takes the weekday's usual (only
  when the day is not that already). Below, quick choices (Früh 7–9,
  Mittag 12–14, Abend ab 18, Ganzer Tag), from–to selects per span on the
  half hour, "+ Noch eine Zeit", "Als übliche Zeit für <Wochentag>
  merken" (once there are times) and Speichern; "Wieder offen" and
  "Abbrechen" are quiet links at the end. "Mehrere Tage auf einmal" turns
  the rows into a pick list; "n Tage eintragen" opens the same editor for
  all of them, one PUT a day, where "Jeder wie meistens" gives each its
  own weekday's usual and leaves days without one as they were. Several
  days have no "merken". A declined row is hatched and says "Passt nicht"; an
  open one says "offen · antippen" in the warning colour (Seb,
  2026-10-29), and above the rows "In den nächsten zwei Wochen noch offen: n von 14
  Tagen" says what is left to think about. Like the Sunday reminder and
  `daysEntered`, it counts only the first 14 days (`availability.NearDays`):
  weeks three and four are for planning ahead, nobody is asked to fill them. A declined day without times has no
  Speichern; Speichern after removing a day's times keeps a declined day
  declined. A button fills the open days that have a usual time, one
  day after another, on request. Venues are chips from the latest
  snapshot.
- The nightly `/reap` deletes spans and declined days two days gone
  (`internal/platform/retention`).

## Deliberately not

- **No groups here.** Groups read the counts, and for Wer kann wann every
  member's days (`groups.md`), through transport; matching
  people against free courts is the games slice's (`games.md`), which
  gets everyone's spans through `Of`.
- **No hourly slots.** Courts open at different times (some at 7:00), so
  the grid is half hours and a span can start at any of them (Seb,
  2026-10-28).
- **No dragging on the line yet**: spans are set with selects and quick
  choices; drawing them on the line may come later.
- **Spans are minutes, not "HH:MM"**, like the snapshot's `Slot`, so the
  app compares them with free courts directly.

## Traps

- "Today" is Vienna's: just after midnight UTC it is already tomorrow
  there. Tests set `Service.Now`.
