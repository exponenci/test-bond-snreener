BEGIN;

ALTER TABLE canonical_facts DROP CONSTRAINT canonical_facts_kind_check;
ALTER TABLE canonical_facts ADD CONSTRAINT canonical_facts_kind_check CHECK (kind IN (
    'instrument', 'identifier', 'bond_terms', 'bond_event', 'issuer',
    'risk_group', 'issuer_group_membership', 'guarantor', 'price',
    'calendar', 'account', 'cash', 'operation', 'position', 'pending_order',
    'bond_universe', 'order_book', 'liquidity', 'benchmark_curve', 'source_coverage'
));

INSERT INTO schema_migrations (version) VALUES (4);
COMMIT;
