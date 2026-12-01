-- Paying one's share after a game (docs/design/games.md, Seb 2026-12-01):
-- whoever booked paid the venue, everyone else in says they paid them.

-- pay: whether the game asks its players to say they paid. Games played
-- before this existed were settled outside the app and ask nothing.
ALTER TABLE games ADD COLUMN pay boolean NOT NULL DEFAULT true;
UPDATE games SET pay = false WHERE day < DATE '2026-12-01';

-- paid_at: when they paid, as they or whoever booked said; paid_by: who said so.
ALTER TABLE game_players
    ADD COLUMN paid_at timestamptz,
    ADD COLUMN paid_by text CHECK (paid_by = lower(paid_by));
