# Module Index

This file is the entry point for the architecture. Detailed behavior lives beside the implementation it describes.

| Area | Responsibility | Documentation |
|---|---|---|
| Invoice | Invoice lifecycle, validation, accounting mutations, and queries | [`internal/invoice/README.md`](internal/invoice/README.md) |
| Journal | Manual journals, income, expenses, and accounting-entry invariants | [`internal/journal/README.md`](internal/journal/README.md) |
| Bill | Supplier bills, receiving, payments, and payable accounting | [`internal/bill/README.md`](internal/bill/README.md) |
| Credit note | Customer credits, linked-invoice settlement, and reversing accounting | [`internal/creditnote/README.md`](internal/creditnote/README.md) |
| Account | Chart of accounts, cash classification, and deletion protection | [`internal/account/README.md`](internal/account/README.md) |
| Contact | Customers, suppliers, pricing attributes, and portal family identity | [`internal/contact/README.md`](internal/contact/README.md) |
| Company | Seller profile, validated invoice defaults, and the book lock date | [`internal/company/README.md`](internal/company/README.md) |
| Access | Users, roles, password storage, and authorization invariants | [`internal/access/README.md`](internal/access/README.md) |
| API tokens | Scoped bearer credential issuance, lookup, and revocation | [`internal/apitoken/README.md`](internal/apitoken/README.md) |
| Remote MCP | Streamable-HTTP JSON-RPC at /mcp; protocol shell replaying into the JSON API | [`internal/mcpserver/README.md`](internal/mcpserver/README.md) |
| OAuth AS | First-party OAuth 2.1 (code+PKCE, dynamic registration) for remote MCP clients | [`internal/oauthas/README.md`](internal/oauthas/README.md) |
| Document numbers | Atomic monthly business-document sequences | [`internal/documentnumber/README.md`](internal/documentnumber/README.md) |
| Reporting | Read-only financial projections for dashboard, reports, and report endpoints | [`internal/reporting/README.md`](internal/reporting/README.md) |
| School calendar | School closures, effective billing days, and Google Calendar sync | [`internal/schoolcalendar/README.md`](internal/schoolcalendar/README.md) |
| Idempotency | 24-hour replay cache for JSON mutations | [`internal/idempotency/README.md`](internal/idempotency/README.md) |
| Audit | Best-effort business and security event recording | [`internal/audit/README.md`](internal/audit/README.md) |
| JSON API | Versioned JSON transport, authentication, errors, pagination, and idempotency | [`internal/api/README.md`](internal/api/README.md) |
| Telegram bot | Staff bookkeeping from Telegram; a JSON API client using each user's own token | [`cmd/telegram-bot/README.md`](cmd/telegram-bot/README.md) |
| Invoice templates | Invoice pages and HTMX fragment contracts | [`templates/invoices/README.md`](templates/invoices/README.md) |

## Dependency direction

HTML/HTMX and JSON code are adapters. They translate HTTP input, call a business module, and translate its result. Business modules own validation, authorization, lifecycle rules, transactions, and typed errors. SQLite details remain private to module implementations.

Business modules may call external integrations through a narrow interface when production and test adapters both exist. Modules must not import HTML templates or JSON response types.
