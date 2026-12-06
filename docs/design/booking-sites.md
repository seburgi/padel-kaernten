# The booking sites, and how to add a venue

## How it works

- The venues are `services/api/internal/slots/sites/venues.json`, embedded
  in the binary. Each names its `platform` and what that platform needs.
  A venue with `"enabled": false` is skipped.
- Every site is read with one honest client: the User-Agent
  `PadelKaernten/1.0 (+https://padel.burgstaller.me)`, 25 seconds per
  request, anything but a 200 is a failure of that venue.
- Only free times are kept: court, day, from, to and, where known, the
  price per hour (euro cents). Times are Europe/Vienna.
- `go run ./cmd/sites` in `services/api` asks every site once and prints
  the snapshot, to try a new venue.

| Venue | Courts | Price (court/hour) | Price from |
|---|---|---|---|
| Padelbase Annenheim | 4 × outdoor | 16–32 € (winter 16–24 €) | booking site |
| Padel Ten Villach | 3 × indoor | 20–36 € | booking site + padelten.at |
| Sportunion Klagenfurt | 3 × outdoor | 22 € / 30 € from 16:00 | booking site |
| Arena One | 6 × indoor | 40 € / 48 € | arenaone.at |
| smash Pörtschach | 3 × outdoor | 28 € / 36 € | booking plan |
| Padel Campus Moosburg | 2 × outdoor | 28 € / 32 € | Padelmates (9 days ahead) |
| Padel Campus St. Veit | 3 × outdoor | 28 € / 32 € | Padelmates (9 days ahead) |

Fields every venue may have besides its platform's:

| Field | What for |
|---|---|
| `area` / `area_by_court` | `halle`, `freiluft` or `ueberdacht` (Eversports says so itself) |
| `price_classes` | eTennis price classes missing from its legend, e.g. `{"price38510": 34}` |
| `price_rules` | fixed prices in €/h when the site shows none (weekdays 0=Mon … 6=Sun) |
| `price_note` | a note shown under the venue |
| `address` | for the map link |
| `sources` | where the court type and prices come from |

### eTennis (`etennis.go`)

Recognised by "powered by eTennis.at" in the page title, on domains like
`*.tennisplatz.info` or their own (buchung-padelbase.at).

- `GET {base_url}/reservierung?c={category_id}&d={unix midnight}`: server
  rendered HTML, one request per week.
- `category_id` is `c=` from the booking URL; a venue can have several
  (sand, padel, kids), all linked in the menu. Take the padel one.
- Per day a `day-courts` block (court names) and a `day-body` with one
  `<div class="court" data-cid=…>` per court. Free cells are
  `class="slot av …" data-begin="<unix>" data-size="<units>"`; booked ones
  carry `res`, past ones `pastSlot`. A unit is the spacing of the time
  scale on the left (`time-schedule-left`), mostly 30 minutes.
- Depending on the client 1 or 7 days are rendered; the header's `data-dt`
  per day is in the order of the `day-body` blocks.
- Padelbase has venues all over Austria under one domain: only the
  Carinthian ones belong here.

### Wansport (`wansport.go`)

Italian, on `<venue>.wansport.com`.

- `GET {base_url}/de-de/index.php?option=com_wsinit&task=prenotazioni.getPannelloPrenotazioni&format=raw&filtroData=YYYY-MM-DD&filtroSport={sport_id}`:
  JSON, no sign-in, one request per day.
- `sport_id` is `filtroSport=` in the requests of `/de-de/bookingspanel`;
  padel at Arena One is `15`.
- `dati.sedi[].risorse[]` are the courts, `tslots` the opening grid (30
  minutes), `listaPrenotazioni` the bookings. Free is the grid minus the
  bookings. `isFuoriFinestraTemporale: true` means the day is outside the
  booking window (Arena One: about ten days ahead). A day with no court
  inside the window is `notBookable`, not "no court free" (since
  2026-12-06, when the snapshot grew to 28 days).

### Eversports (`eversports.go`)

`www.eversports.at/s/<slug>` (overview), `/sb/<slug>` (booking plan).
Behind Cloudflare.

- Grid and prices: `POST /api/booking/calendar/update` (form encoded) with
  `facilityId, facilitySlug, sport[id], sport[slug], sport[name],
  sport[uuid], date, type=user`: HTML with `<td data-state="free"
  data-date data-start="HHMM" data-end data-price data-court>`. Everything
  there is marked free.
- Booked: `GET /api/slot?facilityId=…&startDate=YYYY-MM-DD&courts[]=…`,
  a list of `{date, start, court}` (sometimes wrapped as `{"slots": […]}`).
  Free is the grid minus that list.
- The ids: open `/sb/<slug>` in a browser, click "next week" and read the
  body of `calendar/update`. The court ids come from the HTML.
- At most 21 days ahead (`data-max-calendar-days`, `eversportsMaxDays`).
  Later days of the snapshot are not asked and are `notBookable`: the
  calendar still shows its grid there, all free, though nobody can book.

### Padelmates (`padelmates.go`)

The club's page is `https://padelmates.se/club/<club_id>` (the id is in
share links like `padelmates.co/share/app/club_info/<club_id>`).

- `GET https://fastapi-production-fargate.padelmates.io/player/player_booking/all_courts_slot_prices_v3?club_id=…&start_datetime=<ms>&end_datetime=<ms>&lang=de`:
  JSON, no sign-in, one request per day.
- `originalCourts[]`: courts with `sport_type`, `court_type_enum`
  (INDOOR/OUTDOOR) and their prices per time window.
- `allSlots[]`: every bookable option (30–120 minutes) with
  `reservedIntersection` when taken. Free is what a free option covers.
- Mostly 9 days ahead (`future_booking_days`), then
  `too_early_for_advance_booking: true`.

## Booking at Padel Ten, Seb alone

Seb asked for the app to book at Padel Ten with his own login and pay from
his Spielguthaben there (Seb, 2026-12-02). eTennis has no API for it, but
Padel Ten allows it. Only Seb's account, kept in Secret Manager, never
anyone else's.

- **The login** is the secret `padel-etennis-login` (Seb adds it by hand,
  JSON `{"username": "…", "password": "…"}`; `infra/platform/app-padel.tf`
  in burgstaller-platform), handed to the API as `ETENNIS_LOGIN`. The
  platform's stand-in "not set yet", an empty value or anything
  unreadable turns booking off (`sites.ParseLogin`, log `booking`
  on:false). A new version counts from the next deploy. Only the API's
  account reads it (and Terraform's plan, as for every secret of the app).
  An account that signs in to eTennis with Google or Apple has no password
  and cannot be used.
- **Who**: the owner alone (`OWNER_EMAIL`), on a proposed game they
  proposed or are in (Seb, 2026-12-03: also the others' games he plays) at a venue with `"booking": true` in venues.json (only eTennis
  ones; today Padel Ten), whose day is not over. The game then carries
  `canBook`, and the app shows "Bei Padel Ten buchen" beside "Gebucht".
  Everyone else gets no button and 403 from the API.
- **How** (`sites/etennisbook.go`), as the page's own scripts do it, with
  a cookie jar per run and the honest User-Agent: `GET
  /reservierung?c=…&d=<midnight>` for the session's cookie; `POST
  /ajax/user/login` (form: `username`, `password`; JSON `success`,
  which is 1 or 0 rather than true or false, and `message`); the page again, signed in, to find the court's `data-cid` by
  its name and check the cell at the start is `av` and free for the whole
  game; `POST /ajax/reservation/init` (form: `c` the court's id, `begin`
  the start in Unix seconds, `slots` the cells after it up to the next
  booking, as the page counts them, `a`, `id`, `prid` empty, `edit` 0).
  Its JSON is `success` with `html`, the booking form, or `login`,
  `nores` with `msg` (taken), `error`.
- **The form** (Padel Ten, seen 2026-12-02): a select `endtime` (the
  possible ends; the option's value is the end in Unix seconds, its label
  the time), radios `payment` (only "über Wertguthaben <name> (derzeit
  € …)" for Seb), hidden `promotioncode` and icons, and the button
  `data-path="reservation/save"`. The price is not in the form.
- **The preview** (`POST /api/v1/games/{id}/booking/preview`) opens the
  form and says which end and payment the booking would pick (`ends`,
  `pays`), and `bookable` when it has both and the game starts more than
  24 hours from now. The log `booking preview` keeps the form's shape
  (field names, kinds, required, how many options), never the options
  themselves, which may list players by name. It asks
  `reservation/check` too, and its clues log that answer's keys and
  the shape of every part of the check's answer (`sites.shapeOf`:
  objects by their keys, HTML by its fields, values only where they
  cannot carry a name), the form's tags without their words
  (`sites.skeleton`), and the script lines before the page's own call to it
  (`submit: …`), how the page builds what it asks. Nothing that books is sent.
- **Booking** (`POST /api/v1/games/{id}/booking`, "Jetzt buchen" in the
  sheet) opens the form anew and fills it as the page would send it
  (`sites.fill`): every field as it stands (radios and checkboxes only
  when checked), the end select at the game's end (by its value in Unix
  seconds or the time in its label), the payment whose label says
  Guthaben, never another, plus the button's `data-*` as jQuery's
  `data()` names them. Then, as the page does whenever the end changes,
  `POST /ajax/reservation/check` with the fields, as the page sends
  `form.reservation-data` serialized. Its hidden `players` and `suser`
  (Seb's own id), `court` and `starttime` are written in single quotes,
  which the app first missed: "Startzeit fehlerhaft", then price 0,00,
  `submit` 0 and "splitFactor invalid 1" on save (2026-12-02); `attr`
  reads all three quotings since. `success` 0 refuses, nothing saved,
  and so does `submit` 0 (Padel Ten does not call the form ready). Its
  JSON brings `units.content` (the ends again, picked anew) and
  `paymentOptions.content`, the payment section with the payment by
  Guthaben (`credit_euro`) and how the price is split
  (`splitpriceoption`, `split`); those fields join the form.
  A check whose payment section has no payment by Guthaben refuses.
  Finally `POST /ajax/<data-path>`. A form without that
  end or a payment by Guthaben is refused (`ErrForm`), nothing sent. JSON
  `success` books; `nores` is taken, `login` signed out, anything else
  the site's own words. On success the game is marked booked (the push
  tells those in); if that fails after the site booked, the log says
  `booked at the venue but not marked booked`.
- **Cancelling at Padel Ten** (Seb, 2026-12-02). On a game he booked
  there (`booked_by`, or his own proposal), Seb alone (`canCancel`) gets "Bei Padel Ten stornieren". The
  day's page has the reservation as a `res` cell with its `data-id`; the
  page's scripts are static and public (`/js/setup.js`): a click on it
  calls `initReservation` (`POST /ajax/reservation/init` with `c`,
  `begin`, `id`, `slots` the cells up to the next reservation, `a`,
  `edit` 0, `prid` from `.calendar`), which shows the modal
  `reservation-show`. Its `#reservation-delete` is an `.ajax-modal`
  button (`initAjaxModal`: `POST /ajax/<data-path>` with its `data-*` as
  jQuery's `data()` names them): `reservation/delete` with `id`, `path`,
  `prompttext` and `promptanswer`, the note the page asks for first (the
  app sends none). Seen 2026-12-02: Padel Ten refunds in full as
  Spielguthaben until 24 hours before.
  - The preview (`POST /api/v1/games/{id}/booking/cancel/preview`,
    `sites.PreviewCancelETennis`) finds and opens the reservation, which
    changes nothing, and says `found` and `cancellable` (its Stornieren
    button is there and the game starts more than 24 hours from now). The
    log `cancel preview` keeps the cells' and the modal's tags without
    words, its buttons (attributes that may hold a name or a mail
    hidden) and script lines.
  - "Jetzt stornieren" (`POST /api/v1/games/{id}/booking/cancel`,
    `sites.CancelETennis`) does the same and sends the button. JSON
    `success` without a new modal cancels; an answer that opens another
    modal is refused and nothing more is sent; no reservation there is 409
    `no-reservation`. On success the game is proposed again
    (`games.Unbook`: no longer booked, no code, who is in stays in) and
    those in and waiting hear "Nicht mehr gebucht" (decided by Seb); if
    that fails after the site cancelled, the log says `cancelled at the
    venue but not set back`. Never within 24 hours (409 `too-late`).
- **Booking by itself** (Seb, 2026-12-03: "bei Spielen wo ich dabei bin
  automatisch die Buchung übernehmen, wenn 4 Spieler beisammen sind", and
  the same day, with the Konto: "Alle in einer Gruppe in der auch ich
  dabei bin"; `transport/autobook.go`). When an answer fills a game (event
  `full`, or `moved-up`) that is proposed, at a venue the app books at,
  with every place taken by someone in, in a group the owner is a member
  of, whether he plays or not, and the switch on (`wantsAuto`), the API
  puts a task on the queue padel-notify that comes back to `POST
  /tasks/book` (only the API's own account, as `/tasks/notify`): a queue
  because Cloud Run takes the CPU away once the answer is out, and a
  booking takes seconds. The task reads the game again, books it as
  "Jetzt buchen" does and marks it booked by the owner
  (`games.BookWithLogin`, which needs him in the group, not in the game;
  `booked_by`, migration 0015), so the shares go to his Konto
  (`konto.md`). Before it fills, the game carries `autoBook` and whoever
  proposed it reads that the app books it; "Gebucht" by hand still works
  and the app then leaves it. When it fills, whoever proposed it hears
  "Die App bucht jetzt selbst, du musst nichts tun" instead of "Jetzt
  buchen"; the others hear "Gebucht" as usual; the owner hears
  "Automatisch gebucht" (with the credit left) or "Nicht automatisch
  gebucht" with why (court gone, Padel Ten's own words such as too little
  credit, no answer), and so does whoever proposed it when the owner does
  not play. Within 24 hours of the game it books nothing and says to book
  directly. It never tries another court or time. The task always answers
  204 once it ran, so the queue never books twice; a second task finds the
  game booked. Games that were full before this existed are left until
  something fills them again.
- **The switch** (`auto_booking`, migration 0018; `GET`/`PUT
  /api/v1/booking/auto`, the owner alone): on until the owner turns it off
  on Mehr ("Automatisch buchen"). Off, the app books nothing by itself,
  not even his own games; booking by hand from the app stays. No limits
  on debt, credit or open bookings (Seb, 2026-12-03: "Wenn es sich
  ausgeht geht es sich aus").
- **Cancelling along** (Seb, 2026-12-03; `transport/release.go`): when
  whoever proposed a game booked with the owner's login (by hand or by
  the app: booked, `bookedBy` the owner, at a venue the app books at)
  calls it off or moves it to another time, day or venue, `UpdateGame`
  reads the game before the write and, once the write is in, cancels that
  reservation as "Jetzt stornieren" does, before it answers. The owner
  hears "Storniert", or "Nicht storniert" with Padel Ten's words. Within
  24 hours a booked game can be neither called off nor moved (`konto.md`,
  "Locked within 24 hours"), so the app never has to. None there is fine
  and only logged.
  The game's own change never fails for it. Another court at the same
  time keeps the game booked, so the app cancels nothing and tells the
  owner "Anderer Platz" to change it on Padel Ten's page.
- **Spielguthaben** (Seb, 2026-12-03: "das aktuelle Guthaben immer wieder
  mal synchronisieren ... pro Spiel, das gebucht wurde";
  `transport/credit.go`, `games/credit.go`, migration 0016): the payment
  choice of the booking form names it ("über Wertguthaben … (derzeit €
  150,00)"), so every booking the app makes, by hand or by itself, keeps
  that amount (`sites.Cents`, `Booked.Credit`) with the game and its
  price in `venue_credit`, one row per venue. `GET /api/v1/booking/credit`
  (the owner alone, else 403 `not-owner`; 404 `no-credit` before the
  first booking) hands the credit after it (the amount less the game's
  price) and the amount before; Mehr shows it to him under the pages
  (`games/Credit.tsx`), "Automatisch gebucht" says it too. Nothing else
  asks Padel Ten for it: a cancel, or money loaded on the site, shows
  only with the next booking.
- **Never within 24 hours** of the game (Seb, 2026-12-02): Padel Ten
  cancels for free only until then, so the API answers 409 `too-late`
  and the sheet has no "Jetzt buchen". Test bookings are always several
  days ahead.
- **Twice**: a booked game has no `canBook` (409 `booking-off`), and a
  second try would find the court taken; the button is off while one
  runs.

## Deliberately not

- **No names, ever.** Wansport's bookings carry the bookers' names
  (`lista_organizzazioni`) and Padelmates' `reservedBookings` details;
  neither is read beyond the times.
- **No pretending to be a browser.** The old script impersonated Chrome to
  get past Cloudflare; the API does not. If Eversports refuses it, that
  venue shows as not reachable. Booking at Padel Ten makes the page's own
  calls, but as the app, with its own User-Agent.
- **No one else's login.** Booking uses Seb's account alone; storing
  other people's passwords would make the app answer for them (Seb,
  2026-12-02: first only his).
- **No guessing.** A booking without a start or end, or a court without a
  name, is skipped rather than shown.

## Traps

- **A game the app booked for Seb stays the proposer's to change.** If
  they tap "Gebucht" while the app books, the task finds the game booked
  and stops, but a booking already sent stays. A cancel along happens in
  the request of whoever changed the game; if the API dies in between,
  the reservation stays and nobody hears of it.
- **The sites change without notice.** Eversports' `/api/slot` changed its
  shape once already. The tests read saved pages (`testdata/`, names
  removed); when a site changes, save a new page there and fix the reader.
- Arena One's bookings include markers without dates; the old Python
  script fell over them (KeyError) and lost the venue.
