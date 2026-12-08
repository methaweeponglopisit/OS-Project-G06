CREATE TABLE products (
  barcode TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  price INTEGER NOT NULL CHECK (price >= 0),
  stock INTEGER NOT NULL DEFAULT 0 CHECK (stock >= 0),
  weight_g INTEGER NOT NULL CHECK (weight_g > 0),
  weight_min_g INTEGER NOT NULL,
  weight_max_g INTEGER NOT NULL,
  active INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT NOT NULL DEFAULT (datetime('now','localtime')),
  CHECK (weight_min_g <= weight_g AND weight_g <= weight_max_g)
);

CREATE TABLE promotions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  barcode TEXT NOT NULL REFERENCES products(barcode),
  type TEXT NOT NULL CHECK (type IN ('percent','buy_x_get_y')),
  value1 INTEGER NOT NULL,
  value2 INTEGER NOT NULL DEFAULT 0,
  start_date TEXT,            -- NULL = ไม่จำกัด
  end_date TEXT,
  active INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('admin','cashier')),
  active INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE orders (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  created_at TEXT NOT NULL DEFAULT (datetime('now','localtime')),
  subtotal INTEGER NOT NULL DEFAULT 0,
  discount_total INTEGER NOT NULL DEFAULT 0,
  total INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'open'
    CHECK (status IN ('open','paid','failed','cancelled')),
  weight_status TEXT NOT NULL DEFAULT 'pending'
    CHECK (weight_status IN ('pending','pass','fail','overridden')),
  payment_ref TEXT,
  paid_at TEXT
);

CREATE TABLE order_items (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  order_id INTEGER NOT NULL REFERENCES orders(id),
  barcode TEXT NOT NULL REFERENCES products(barcode),
  name TEXT NOT NULL,                  -- ชื่อตอนซื้อ
  qty INTEGER NOT NULL CHECK (qty > 0),
  unit_price INTEGER NOT NULL,
  discount INTEGER NOT NULL DEFAULT 0,
  line_total INTEGER NOT NULL
);

CREATE TABLE weight_checks (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  order_id INTEGER NOT NULL REFERENCES orders(id),
  expected_min_g INTEGER NOT NULL,
  expected_max_g INTEGER NOT NULL,
  measured_g INTEGER NOT NULL,
  result TEXT NOT NULL CHECK (result IN ('pass','fail')),
  checked_at TEXT NOT NULL DEFAULT (datetime('now','localtime'))
);

CREATE TABLE stock_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  barcode TEXT NOT NULL REFERENCES products(barcode),
  change INTEGER NOT NULL,             -- ลบ = ขายออก
  reason TEXT NOT NULL,                -- 'sale','restock','adjust'
  order_id INTEGER REFERENCES orders(id),
  created_at TEXT NOT NULL DEFAULT (datetime('now','localtime'))
);

CREATE INDEX idx_order_items_order ON order_items(order_id);
CREATE INDEX idx_orders_created ON orders(created_at);
CREATE INDEX idx_promotions_barcode ON promotions(barcode);
