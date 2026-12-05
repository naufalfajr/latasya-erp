-- Journals dated on or before this day cannot be added, changed or deleted.
-- NULL means nothing is locked.
ALTER TABLE company_profile ADD COLUMN books_locked_through TEXT;
