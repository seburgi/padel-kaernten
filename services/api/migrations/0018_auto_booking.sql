-- Whether the app books games at Padel Ten by itself with the owner's
-- login (docs/design/booking-sites.md, "Booking by itself"): also the
-- games of his groups he does not play in (Seb, 2026-12-03). One row; no
-- row is on. The owner can switch it off on Mehr, and back on.
CREATE TABLE auto_booking (
    one        boolean PRIMARY KEY DEFAULT true CHECK (one),
    active     boolean NOT NULL,
    changed_by text NOT NULL,
    changed_at timestamptz NOT NULL DEFAULT now()
);
