-- ส่วนเสริมของธนาคารจำลอง ใช้ฐานข้อมูลเดียวกับ schema.sql ของร้าน
-- (users เดิมเป็นพนักงาน admin/cashier ส่วนลูกค้าธนาคารแยกเป็น customers)
-- เงินเป็นสตางค์ทั้งหมด

CREATE TABLE IF NOT EXISTS customers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  pin_hash TEXT NOT NULL,
  name TEXT NOT NULL,
  account_no TEXT NOT NULL UNIQUE,
  balance INTEGER NOT NULL DEFAULT 0 CHECK (balance >= 0),
  active INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS bank_transactions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  customer_id INTEGER NOT NULL REFERENCES customers(id),
  type TEXT NOT NULL CHECK (type IN ('topup','payment')),
  amount INTEGER NOT NULL CHECK (amount > 0),      -- ยอดที่จ่ายจริงครั้งนี้
  order_id INTEGER REFERENCES orders(id),          -- เฉพาะ payment
  status TEXT NOT NULL CHECK (status IN ('success','failed')),
  reason TEXT,
  balance_after INTEGER NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now','localtime'))
);

CREATE INDEX IF NOT EXISTS idx_bank_tx_customer ON bank_transactions(customer_id);
CREATE INDEX IF NOT EXISTS idx_bank_tx_order ON bank_transactions(order_id);
