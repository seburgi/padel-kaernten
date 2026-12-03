-- The Konto (docs/design/konto.md, Seb 2026-12-03): instead of paying each
-- game's share, everyone has a running account with whoever paid for
-- them. Every movement is a row that is never changed; a change to an
-- amount is a row of its own.

-- konto: the game's shares go on the accounts once it is over. Games from
-- before keep "Bezahlen" (pay) and stay off the accounts (Seb: "nur ab
-- jetzt"); new games use the accounts instead of pay.
ALTER TABLE games ADD COLUMN konto boolean NOT NULL DEFAULT true;
UPDATE games SET konto = false;
ALTER TABLE games ALTER COLUMN pay SET DEFAULT false;
-- settled_at: when the game's shares went on the accounts.
ALTER TABLE games ADD COLUMN settled_at timestamptz;

-- late_out: said no within 24 hours of a booked game with no reserve to
-- take the place; they pay their share anyway (Seb, 2026-12-03).
ALTER TABLE game_players ADD COLUMN late_out boolean NOT NULL DEFAULT false;

-- An expense someone paid for others after a game, e.g. a round of drinks.
CREATE TABLE expenses (
    id         bigserial PRIMARY KEY,
    game_id    bigint NOT NULL REFERENCES games (id) ON DELETE CASCADE,
    payer      text NOT NULL CHECK (payer = lower(payer)),
    note       text NOT NULL,
    written_by text NOT NULL,
    written_at timestamptz NOT NULL DEFAULT now()
);

-- One movement between two people. cents is how much more debtor owes
-- creditor (negative: less). kind: share (a game's share, to whoever
-- booked), expense (a part of an expense, to whoever paid it), payment
-- (money that went from debtor to creditor, negative), rejected (a
-- payment the creditor says never came, ref the payment), change (a
-- participant changed a share or a part, ref the line, cents the
-- difference).
CREATE TABLE konto_entries (
    id         bigserial PRIMARY KEY,
    debtor     text NOT NULL CHECK (debtor = lower(debtor)),
    creditor   text NOT NULL CHECK (creditor = lower(creditor)),
    cents      integer NOT NULL,
    kind       text NOT NULL CHECK (kind IN ('share', 'expense', 'payment', 'rejected', 'change')),
    game_id    bigint REFERENCES games (id) ON DELETE SET NULL,
    expense_id bigint REFERENCES expenses (id) ON DELETE SET NULL,
    ref        bigint REFERENCES konto_entries (id),
    note       text,
    written_by text NOT NULL,
    written_at timestamptz NOT NULL DEFAULT now(),
    CHECK (debtor <> creditor)
);
CREATE INDEX konto_entries_debtor ON konto_entries (debtor);
CREATE INDEX konto_entries_creditor ON konto_entries (creditor);
CREATE INDEX konto_entries_game ON konto_entries (game_id);
CREATE UNIQUE INDEX konto_entries_one_share ON konto_entries (game_id, debtor) WHERE kind = 'share';
CREATE UNIQUE INDEX konto_entries_one_rejection ON konto_entries (ref) WHERE kind = 'rejected';
