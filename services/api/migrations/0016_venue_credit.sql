-- The owner's Spielguthaben at a venue the app books at, as its booking
-- form showed it before the app's latest booking there (Seb, 2026-12-03:
-- "das aktuelle Guthaben immer wieder mal synchronisieren ... pro Spiel,
-- das gebucht wurde"). One row per venue; each booking replaces it.
-- before_cents: what the form showed; price_cents: what that game cost,
-- NULL when unknown; the credit after is the one less the other.
CREATE TABLE venue_credit (
    venue_id     text PRIMARY KEY,
    venue_name   text NOT NULL,
    before_cents integer NOT NULL,
    price_cents  integer,
    game_id      bigint REFERENCES games (id) ON DELETE SET NULL,
    seen_at      timestamptz NOT NULL DEFAULT now()
);
