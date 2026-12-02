-- Seb's test booking at Padel Ten (game 7, Do 10.12. 06:00, Platz 1) was
-- booked from the app on 2026-12-02 and then called off in the app by
-- mistake; Seb asked to have it back as booked (2026-12-02). The booking
-- at Padel Ten itself was not touched. Only this game, only while it is
-- still the cancelled test.
UPDATE games
   SET state = 'booked', cancel_note = NULL
 WHERE id = 7 AND state = 'cancelled' AND venue_id = 'padel-ten-villach'
   AND day = DATE '2026-12-10' AND start_min = 360 AND booked_at IS NOT NULL;
