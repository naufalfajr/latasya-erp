-- Optional override of the cash flow statement section; NULL uses the default mapping.
ALTER TABLE accounts ADD COLUMN cash_flow_category TEXT
    CHECK (cash_flow_category IN ('operating', 'investing', 'financing'));
