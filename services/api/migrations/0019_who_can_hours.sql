-- The hours someone sees in Wer kann wann (docs/design/groups.md, "Wer
-- kann wann"; Seb, 2026-12-06): minutes after midnight in Vienna, on the
-- availability grid, at least two hours apart. Everyone starts at 7 to 22.
ALTER TABLE people
    ADD COLUMN who_can_from smallint NOT NULL DEFAULT 420,
    ADD COLUMN who_can_to   smallint NOT NULL DEFAULT 1320,
    ADD CONSTRAINT people_who_can_hours CHECK (
        who_can_from >= 360 AND who_can_to <= 1440
        AND who_can_from % 30 = 0 AND who_can_to % 30 = 0
        AND who_can_to - who_can_from >= 120
    );
