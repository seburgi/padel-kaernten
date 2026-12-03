-- Whoever booked a game when it was not whoever proposed it (Seb,
-- 2026-12-03: the app books at Padel Ten with Seb's login on every game he
-- is in, also the others'). Whoever booked paid the venue and is paid the
-- shares. NULL is whoever proposed it, as for every game before.
ALTER TABLE games ADD COLUMN booked_by text CHECK (booked_by = lower(booked_by));
