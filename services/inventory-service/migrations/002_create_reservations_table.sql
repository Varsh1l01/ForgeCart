-- One row per (order, product) reservation so that release/commit use the exact
-- reserved quantity and are idempotent.
CREATE TABLE IF NOT EXISTS reservations (
    order_id UUID NOT NULL,
    product_id UUID NOT NULL,
    quantity INT NOT NULL CHECK (quantity > 0),
    created_at TIMESTAMP DEFAULT NOW(),
    PRIMARY KEY (order_id, product_id)
);
