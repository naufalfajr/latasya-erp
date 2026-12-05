# Company module

This module owns the application's single company profile, including invoice
defaults and validation of the default revenue account. Public and invoice
views use its read method; only an authorized administrator may update it.

## Book lock

`company_profile.books_locked_through` is the last locked day; NULL means the
books are open. `LockBooks` moves it forward or back, for administrators only,
and writes an audit event. The date must be before today in WIB. The API and
MCP can only read it (`GET /api/v1/reports/book-lock`), so a blocked client
cannot unlock the books itself.

Every transaction that inserts, updates, or deletes a journal entry must call
`LockConflict` with each affected date (old and new for an update), after its
first write: reading first makes a concurrent writer fail with `SQLITE_BUSY`.
The journal, invoice, bill, and credit-note modules return the message as their
own `ConflictError`. `internal/account` also refuses to change the type or cash
classification of an account that has entries in locked books.
