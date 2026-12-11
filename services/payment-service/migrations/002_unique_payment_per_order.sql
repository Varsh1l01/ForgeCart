-- At most one payment per order; makes CreatePayment idempotent.
CREATE UNIQUE INDEX IF NOT EXISTS uq_payments_order_id ON payments(order_id);
