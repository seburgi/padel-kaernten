# Games: when it fits for four, and who is in

## How it works

- **Fits are computed on request, never stored** (`internal/games`,
  `Fits`). `GET /api/v1/groups/{groupId}/fits?minutes=60|90|120` takes the
  latest snapshot's free slots, the members' spans (`availability.Of`)
  and where each drives to, and returns every start, on the venue's step
  (30 minutes unless the site says otherwise), where a court is free for
  the whole game and at least four members are free for all of it. Touching
  slots on one court join into one block first, so a 90-minute game can
  span two half-hour slots. Failed venues, days a site cannot book and
  starts already past in Vienna are left out. Only the courts of the
  group's area count (`groups.md`): transport drops the others before
  `Fits` sees them. Überdacht counts as Halle, as on the courts page; a
  court whose area nobody knows counts only for a group playing anywhere.
- **Only the caller's venues** (Seb, 2026-12-06; transport `drivesTo`):
  the fits endpoint keeps only the venues the person asking drives to
  (`availability.md`), so a time at a venue they did not choose never
  shows, even when others could play there; none chosen keeps every
  venue. So Wann passt es?, Passt für vier on Spielen and Spiel
  vorschlagen show only those, each person their own. The hourly push
  (`notify.md`) and Wer kann wann (`Fours`) still look at every venue
  of the group's area: the push goes only to those who can, and they
  drive there. The page names the venues under the area, "Deine Plätze:
  … · Ändern" (`MyVenuesLine`, handed in by `App.tsx`).
- **One game a day** (Seb, 2026-11-10; transport `played`): a day the
  group has a game already, proposed or booked, at any time, shows no
  fits and no near misses, and whoever is in a game that day in any group
  counts neither as can nor as someone to ask; a fit left with fewer than
  four is none. The hourly run's push does the same (`notify.md`), so
  Spielen, Alle Zeiten and the push agree. This comes before the limit (`All`, `played`, then `Top`), so a game on
  the first day never hides the later days' fits (it did until 2026-12-04). Wer kann wann (`Fours`) still
  shows the whole day.
- **Near misses** ("Fast: eine Person fehlt"): three can, and someone who
  drives there entered nothing for that day, so they might be the fourth.
  A day with no entry still means "can't" for fits (`availability.md`);
  it only makes someone worth asking. Someone who said the day does not
  suit ("Passt nicht") is never asked for it (Seb, 2026-10-29). A near
  miss can be proposed like a fit (Seb, 2026-10-30): the same `POST`, and
  the game waits with one place open until someone says Bin dabei.
- **Fits for three or two** (Seb, 2026-12-04, feedback #79: "alternativ
  3 verfügbaren, alternativ 2 verfügbaren Personen"): the same request
  also hands `fewer`, every start where three or two members can (fewer
  than four), each with `ask` (who drives there and entered nothing for
  the day). `Every` walks the courts as the fits do with at least two,
  transport drops what a day's game settled (`played`, with two), and
  `Fewer` keeps what is short of four, most people first, at most 40 for
  each count. So a time four could play until one of them plays
  elsewhere that day shows under three. `fits` and `nearly` stay as they
  were for Spielen, Spiel vorschlagen and AskGroup.
- **Why it does not fit** (`Fours`, `GET
  /api/v1/groups/{groupId}/fours`, for Wer kann wann in `groups.md`; Seb,
  2026-11-04, feedback #73): every half hour of the window where four
  members can, wherever they drive, with `fits` when a fit of 60, 90 or
  120 minutes covers it. Otherwise `why`, checked over the games of every
  length on the half hour that cover it and that four are free for:
  `short` when there is none (never the same four for an hour), `venues`
  when a court of the group's area is free for one but fewer than four of
  them drive there, `area` when only courts outside the group's area are
  free, `none` when nothing is; `venues` names those venues, or for
  `none` the venues of the area that take no bookings for the day yet.
  Past starts are left out, as in the fits. Computed on request, from the
  same snapshot; 503 `no-snapshot` without one. Beside them, `noCourt`
  (`NoCourt`; Seb, 2026-12-04, feedback #78): every half hour of the 28
  days, however many can, in which no court of the group's area is free
  for a game of the shortest length (60 minutes) covering it, so a lone
  free half hour counts as none; booked out and not open yet are alike.
  Empty when a venue of the area did not answer, since it might have one.
- **Order**: most people first, then day, start and price. At most 40
  fits and 10 near misses; the price per head is the prorated court price
  over four, and none when any part of the game has no price.
- **A game** (`games`, `game_players`, migration 0004) is proposed from a
  fit: `POST /api/v1/groups/{groupId}/games` checks the court is still
  free in the latest snapshot (409 `court-gone` otherwise) and puts the
  proposer in. States: `proposed`, `booked`, `cancelled`.
- **Answers** (`PUT /api/v1/games/{gameId}/players/me`, `in` or `out`):
  four are in; an `in` once it is full becomes a reserve, and when someone
  who was in says `out`, the earliest reserve moves up. A cancelled game or
  one whose day has passed answers 409 `game-closed`.
- **Places** (Seb, 2026-11-11): a game starts with four places, and
  whoever proposed it may give it 2 to 8 (`PATCH /api/v1/games/{gameId}`
  with `players`): two or three when fewer want to play, more to share
  the court. Never fewer than are in (409 `places`); more places let the
  reserves move up in order (`moved-up`), and as many places as are in
  make it full (`full`). `accept` with a reserve's address takes that one
  in, with a place more when the game is full (409 `places` past 8, 409
  `not-reserve` for anyone not waiting). One change per request: `state`,
  `players`, `accept`, `code`, `move` or `remove` (`code` may come with
  `state` booked, `note` with `move` or a cancel). The price per head is over the places, so it
  falls as places are added. Answers, Seats, the push and the hourly
  run all read `players`, never a fixed four.
- **Only the proposer books and cancels** (`PATCH
  /api/v1/games/{gameId}`): booking happens on the venue's own page (the
  app links to it), and "Gebucht" tells the others. Anyone else gets 403. At Padel Ten, Seb (the owner) also has "Bei Padel Ten buchen" on the
  proposed games he proposed or is in (`canBook`), and the app books
  them by itself once every place is taken (Seb, 2026-12-03;
  `booking-sites.md`, "Booking by itself"): it shows what Padel Ten's form would
  book with his login, and "Jetzt buchen" books it from his Spielguthaben
  and marks it Gebucht, booked by him (`Service.Book`; `games.booked_by`,
  migration 0015, is NULL when whoever proposed it booked, and the API
  hands `bookedBy` on a booked game), never within 24 hours of the game
  (`booking-sites.md`). On the games he booked there, "Bei Padel Ten
  stornieren" (`canCancel`) cancels the reservation and sets the game
  back to proposed (`Service.Unbook`, event `unbooked`: no longer booked,
  no code, who is in stays in), also never within 24 hours. When whoever
  proposed such a game calls it off or moves it, the app cancels the
  reservation there too (`booking-sites.md`, "Cancelling along").
- **Locked within 24 hours** (Seb, 2026-12-03: "über die App gar nicht
  mehr möglich"; `konto.md`): a booked game starting in less than 24
  hours can be neither called off, moved nor unbooked, and nobody in may
  say no or be taken out (409 `locked`, `Game.locked`). The game shows
  why instead of "Kann doch nicht", Ändern and Spiel absagen.
- **Access code** (Seb, 2026-11-19; `games.code`, migration 0011): some
  venues, like Padel Ten, send a code to type in at the door. Whoever
  proposed the game enters it in the sheet that "Gebucht" opens (`PATCH`
  with `state` booked and `code`) or later on its own (`code` alone,
  until the game's day is over; empty takes it away). Whoever booked it
  may enter it too: when the app books with Seb's login, Padel Ten mails
  the code to him alone, and "Automatisch gebucht" asks him to enter it
  (Seb, 2026-12-03: the page never shows it, so it cannot arrive by
  itself yet). At most 40
  characters, trimmed. The API hands `code` only to the proposer and
  those in or waiting as reserve (`Game.Sees`); other members of the
  group never get it. On a booked game it stands under the head, large,
  with Kopieren, and Ändern for the proposer, or "Code eintragen" while
  there is none (`Code.tsx`). Entering or changing it on a booked game
  tells those playing (`EventCode`, `notify.md`). A move to another
  time, day or venue drops it; another court at the same time keeps it.
- **Changing a game** (Seb, 2026-11-18: "Neu zusagen ja, herausnehmen
  ja"; `change.go`, migration 0012): whoever proposed it opens "Ändern"
  on the game, until its day is over:
  - **Zeit oder Ort ändern**: `GET /api/v1/games/{gameId}/moves?minutes=`
    (proposer only) lists every free start of the latest snapshot in the
    group's area (`Moves`), one court per venue and start, plus every
    other court at the game's own venue and time ("Gleiche Zeit, anderer
    Platz"); never the game itself, past starts or a day the group has
    another game. The app marks who would have time from "Wann kann ich?"
    (only shown, never entered for them). `PATCH` with `move` (and an
    optional `note`, at most 140 characters) checks the court again (409
    `court-gone`) and the day (409 `day-taken`). Another court at the same
    venue and time keeps every answer and the booking (`court-changed`).
    A new time, day or venue (`moved`): whoever was in is `asked` again
    and keeps their place until they answer; those who said no are asked
    again (their answer is dropped); reserves stay reserves; a booked game
    is proposed again, to be booked anew, without its access code. The
    game keeps where and when it was before and the note
    (`Game.change`), shown as "… hat das Spiel verschoben, vorher …".
  - **`asked`** is a player state: it holds a place (`Held`, for places,
    Accept and the hourly run) but is not in. Bin dabei keeps the place
    (and makes it full when it is the last); Kann nicht lets the first
    reserve up and tells the proposer (`declined`). The app shows asked
    players as outlined rounds, "Warten auf …", and their game under
    "Wartet auf dich" with "Verschoben · passt es dir noch?".
  - **Spieler**: `PATCH` with `remove` and an address takes someone out
    who told the proposer they cannot come (never the proposer; 409
    `not-playing` for anyone not in, asked or reserve). It counts as
    their no: the first reserve moves up into a place they held
    (`removed`, `moved-up`).
  - **Spiel absagen**: a sheet with reason chips (Zu wenige, Platz
    ausgebucht, Etwas kam dazwischen, Wetter) or own words; `state`
    cancelled with `note`, kept as `cancelNote`, shown on the game and
    in the push.
- **Who sees a game**: the members of its group, through the view
  `game_visibility`, like `group_visibility`; anyone else gets 404.
- **In the app** (`services/app/src/games`): "Wann passt es?" on a
  group's page (`/groups/:id/fits`, duration chips, then three parts,
  "Vier können", "Drei können" and "Zwei können", each by day, one card
  per time and people with every venue free then, cheapest first, each
  with its own Vorschlagen (Seb, 2026-11-04: the same time once per venue
  was noise); a card with someone to ask says "Frag …". Three and two
  show five times, then "Alle n Zeiten zeigen"; a part with nothing is
  left out, and without four a card says so and leads to Wann kann ich?.
  The page shows `fewer`, not `nearly`: a near miss is a time for three
  with someone to ask. Proposing from three or two leaves the places open
  until someone says Bin dabei; the proposer can set fewer places in the
  game); the game (`/games/:id`, its places as rounds with a line that says
  what is next, "So geht es weiter" with Vorgeschlagen, Vier sagen zu and
  who books where, Dabei n von 4,
  Ersatz, Können nicht, Noch keine Antwort, and for the proposer Plätze
  (− n +), Aufnehmen beside each reserve, Zur Buchung, Gebucht, Spiel absagen; while people are missing, Gebucht is
  not the primary button and a line says to book once they are four, Seb
  2026-11-04). Those without an answer are sorted by
  what they entered in "Wann kann ich?" for the game's day (Seb,
  2026-10-31, feedback #69; `byTime`): Hätte Zeit (spans cover the whole
  game), Da nicht frei (declined, or part of the game left out) and
  Nichts eingetragen; while the game still wants people, the card on top
  names who would have time. It reads `GET /groups/{id}/availability`, the
  query Wer kann wann uses; without it the names stay one plain list.
  With a group chosen on Spielen (Seb, 2026-11-18; `groups.md`), "Spiel
  vorschlagen" (`Propose`) is the one way into proposing: a sheet with the
  length (`Durations`), the group's three soonest fits (`BestFits` for
  that group alone, bare) and the ways on: Alle Zeiten (its fits), Wer
  kann wann, and Freien Platz selbst wählen (Plätze, whose start times
  ask the group, `AskGroup`); below it the group's waiting games
  (`Waiting` for that group) and its coming ones, and on the group's chip
  how many wait (`WaitingCount`). A fit's card is `FitRow`, and
  `Durations` and `FitRow` are kept apart so moving a game can use them.
  On Spielen with Alle (Seb,
  2026-10-29): "Wartet auf dich" (`Waiting`) holds every proposed game the
  person has not answered, with Bin dabei and Kann nicht on its card and
  the places as rounds (`Seats`); "Deine nächsten Spiele" (`Upcoming`)
  only those they are in or a reserve for; "Passt für vier" (`BestFits`)
  the three soonest 90-minute times from all their groups (one row a
  time, its cheapest venue and "noch n Anlagen frei"), leaving out
  times already a game, with Vorschlagen. Alle Zeiten (shown only when
  there are more than three) opens all of them, by day and from every
  group, in the app's sheet; never one group's page, which made no sense
  on Spielen (Seb, 2026-10-30). Each group's own fits (other lengths,
  near misses) are linked from the bottom of the sheet. Nothing new in the API: the
  lineup says who answered, and the fits are asked per group. A snapshot older than five minutes is refreshed once when
  the fits open, as on the courts. The group screens get the games as
  props from `App.tsx`, so the slices stay apart.
- **Court taken** (Seb, 2026-11-16; `games.Taken`, `courtTaken` on
  every game the API hands out): a proposed game whose court the latest
  snapshot no longer shows free for all of it. Computed on each read from
  the snapshot, never stored, so it comes and goes with the snapshot. It
  says nothing for a booked or cancelled game, one that has started, a
  venue that failed or is missing, or a day the site takes no bookings for
  yet; a court missing from a venue that answered counts as taken, since
  the sites list only courts with a free time. The app marks the game's
  card "Platz nicht mehr frei" on the group's page and on Spielen (Wartet
  auf dich, Deine nächsten Spiele), and the game says what to do: the
  proposer may have booked it already ("Gebucht") or finds another time
  (Spiel verschieben, the move sheet); everyone else is told the
  proposer may have booked it and to ask. It never says someone else
  took it. The hourly run tells the proposer once by push (`notify.md`).
- **Konto** (`konto.md`, Seb, 2026-12-03): games from then on
  (`games.konto`) put their shares on running accounts instead of asking
  each player to pay; `Game.Over` says the end has passed. Bezahlen
  below is only for the games from before.
- **Bezahlen** (Seb, 2026-12-01: "nach einem Spiel bestätigen, dass sie
  ihren Teil bezahlt haben"; `pay.go`, migration 0013): whoever booked a
  game (whoever proposed it, unless the app booked it for Seb:
  `Game.BookedBy`) paid the venue, so once a booked game is over (its
  end passed, in Vienna) everyone else who was in says "Ich habe bezahlt"
  (`PUT /api/v1/games/{gameId}/paid` with their address), and whoever
  booked may tick anyone in off ("Erhalten") when the money came to them
  directly, or take either back. `game_players.paid_at` and `paid_by`
  keep it; the API hands `paid` on each player and `payDue` on the game
  (`Game.PayDue`: booked, over, and `games.pay`). Their share is the price
  per head, over the places. Whoever booked never owes; reserves and those
  out owe nothing. 409 `not-due` before the game is over, `not-playing`
  for anyone not in or whoever booked; 403 for anyone else.
  - **Older games**: `games.pay` is false for every game before
    2026-12-01, settled outside the app, so they ask nothing (Seb,
    2026-12-01: what is still open from before is settled directly).
  - **Where it shows**: on the game, a section Bezahlen (n von m, who paid,
    the buttons) and the headline "Gespielt · noch offen: …" or "alle
    haben bezahlt"; an over game shows nothing to answer, book or change
    any more. On Spielen (Alle and a group) "Bezahlen" (`Owed`) holds
    every such game the person owes for, with Ich habe bezahlt on the
    card, and for whoever booked those where someone still owes them;
    `Upcoming` leaves them out. `GET /api/v1/games` keeps listing a booked
    game of the last 60 days (`PayDays`) while someone owes for it.
  - **Push** (`notify.md`): the morning after (9:00 to 21:00), once, to
    those who still owe; whoever booked hears when someone says they paid.
- **What happened** (`Service.Changed`): proposed, full, moved up, booked,
  unbooked, cancelled, code, moved, court changed, removed, declined and paid, once
  per write; Mitteilungen tell people (`notify.md`).

## Deliberately not

- **Spielen never refreshes the snapshot** for "Passt für vier": the
  schedule keeps it within 30 minutes, and proposing checks the court
  again. Only the group's own fits page asks when it is an hour old.

- **No booking in the app.** The venues' sites take the money and the
  booking; the app links there and is told afterwards.
- **Leaving a group does not take back one's answers** to its games yet.
- **A taken court is not acted on by itself**: the game is not
  cancelled or moved, and only whoever proposed it hears of it by push
  (`notify.md`, kind `taken`); the proposer decides.
- **Old games are not reaped yet**; past days simply drop out of the
  lists.
- **No fits for more or fewer than four.** Fits, near misses, Wer kann
  wann and "Es passt für vier" still look for four; a game of two or three
  is a game of four with places taken away, and more places come from
  the reserves.
- **The access code is not cleared by itself**: it stays when the game is
  cancelled, and nobody but the proposer changes it; only a move to a new
  time or venue drops it, since that booking is gone.
- **No change history**: a game remembers only where it was before its
  last move. The proposer cannot add people (they answer themselves) or
  enter anyone's times, and a move never happens by itself when the court
  is taken.
- **Fewer places never push anyone out.** Someone must say Kann doch
  nicht first.
- **No money in the app, and nothing paid by itself.** The app only keeps
  who said they paid; how (cash, transfer) is theirs. Nobody but the
  player and whoever booked ticks a player off, never the app. One
  reminder only; after 60 days an open game drops out of the lists.
- **No other payer.** Whoever proposed the game is taken to have booked
  and paid; when someone else paid the venue, the app does not know.

## Traps

- Proposing does not check the group's area: a fit was shown, so the
  court is fine, and a game proposed before the area changed stays.

- A fit is only as fresh as the snapshot. Proposing checks the court
  again against the latest snapshot, never against the site itself, so a
  court booked elsewhere in the last minutes can still be proposed.
- "Today" and "now" are Vienna's (`Service.Window`); tests set
  `Service.Now`.
- Answers lock the game row (`FOR UPDATE`) so two people saying yes at
  once cannot both take the fourth place.
