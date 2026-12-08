// Mock Bank backend (Go + SQLite) ใช้ฐานข้อมูลเดียวกับ Self-Checkout
//
// เตรียมโปรเจกต์:
//   go mod init mockbank
//   go get modernc.org/sqlite golang.org/x/crypto/bcrypt
//   วาง main.go, schema.sql, bank_schema.sql ไว้โฟลเดอร์เดียวกัน และวางหน้าเว็บเป็น static/index.html
//
// รัน:   go run .          (ตั้ง DB_PATH ได้ ค่าเริ่มต้น selfcheckout.db)
// build: GOOS=linux GOARCH=arm64 go build -o mockbank .   (Raspberry Pi 3B+ 64-bit)
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var shopSchema string // schema ของร้าน (สร้างเฉพาะเมื่อยังไม่มีตาราง orders)

//go:embed bank_schema.sql
var bankSchema string // ตารางธนาคาร (IF NOT EXISTS รันได้ซ้ำ)

const merchantName = "Self-Checkout Pi"

type Session struct {
	UserID  int64 // staff = users.id, customer = customers.id (แยกด้วย Role)
	Role    string
	Expires time.Time
}

type ctxKey struct{}

var (
	db       *sql.DB
	mu       sync.Mutex
	sessions = map[string]Session{}
)

// ---------- helpers ----------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "ข้อมูลที่ส่งมาไม่ถูกต้อง")
		return false
	}
	return true
}

func sessionOf(r *http.Request) Session { return r.Context().Value(ctxKey{}).(Session) }

func newToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func hash(s string) string {
	h, _ := bcrypt.GenerateFromPassword([]byte(s), bcrypt.DefaultCost)
	return string(h)
}

// auth ตรวจ token และบทบาท ถ้าไม่ระบุ roles = ล็อกอินแล้วเข้าได้ทุกบทบาท
func auth(roles ...string) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			mu.Lock()
			s, ok := sessions[tok]
			if ok && time.Now().After(s.Expires) {
				delete(sessions, tok)
				ok = false
			}
			mu.Unlock()
			if !ok {
				writeErr(w, http.StatusUnauthorized, "กรุณาเข้าสู่ระบบ")
				return
			}
			if len(roles) > 0 && !slices.Contains(roles, s.Role) {
				writeErr(w, http.StatusForbidden, "ไม่มีสิทธิ์เข้าถึง")
				return
			}
			next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, s)))
		}
	}
}

type payCode struct {
	OrderID  int64
	Amount   int64
	Merchant string
}

// รูปแบบ QR: SCPAY1|เลขที่ใบสั่งซื้อ(orders.id)|ยอดเป็นสตางค์|ชื่อร้าน
func parseCode(c string) (payCode, bool) {
	p := strings.Split(strings.TrimSpace(c), "|")
	if len(p) < 4 || p[0] != "SCPAY1" {
		return payCode{}, false
	}
	oid, err1 := strconv.ParseInt(p[1], 10, 64)
	amt, err2 := strconv.ParseInt(p[2], 10, 64)
	if err1 != nil || err2 != nil || oid <= 0 || amt <= 0 {
		return payCode{}, false
	}
	return payCode{OrderID: oid, Amount: amt, Merchant: strings.Join(p[3:], "|")}, true
}

// ---------- database ----------

func mustExec(q string, args ...any) sql.Result {
	res, err := db.Exec(q, args...)
	if err != nil {
		log.Fatal(err)
	}
	return res
}

func initDB() {
	path := os.Getenv("DB_PATH")
	if path == "" {
		path = "selfcheckout.db"
	}
	var err error
	db, err = sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		log.Fatal(err)
	}
	var n int
	db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='orders'").Scan(&n)
	if n == 0 {
		mustExec(shopSchema)
		log.Println("สร้างตารางของร้านจาก schema.sql แล้ว")
	}
	mustExec(bankSchema)

	// ข้อมูลทดลอง: เปลี่ยนรหัสผ่านก่อนใช้งานจริง
	db.QueryRow("SELECT COUNT(*) FROM users").Scan(&n)
	if n == 0 {
		mustExec("INSERT INTO users(username,password_hash,role) VALUES('admin',?,'admin')", hash("admin123"))
		mustExec("INSERT INTO users(username,password_hash,role) VALUES('cashier',?,'cashier')", hash("cashier123"))
	}
	db.QueryRow("SELECT COUNT(*) FROM customers").Scan(&n)
	if n == 0 {
		mustExec(`INSERT INTO customers(username,password_hash,pin_hash,name,account_no,balance)
			VALUES('customer1',?,?,'ลูกค้าตัวอย่าง','123-4-56789-0',50000)`, hash("cust123"), hash("1234"))
	}
}

// ---------- handlers ----------

func login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	if !decode(w, r, &in) {
		return
	}
	var id int64
	var ph, role string
	err := db.QueryRow("SELECT id,password_hash,role FROM users WHERE username=? AND active=1", in.Username).Scan(&id, &ph, &role)
	if err == sql.ErrNoRows {
		role = "customer"
		err = db.QueryRow("SELECT id,password_hash FROM customers WHERE username=? AND active=1", in.Username).Scan(&id, &ph)
	}
	if err != nil || bcrypt.CompareHashAndPassword([]byte(ph), []byte(in.Password)) != nil {
		writeErr(w, http.StatusUnauthorized, "ชื่อผู้ใช้หรือรหัสผ่านไม่ถูกต้อง")
		return
	}
	tok := newToken()
	mu.Lock()
	sessions[tok] = Session{UserID: id, Role: role, Expires: time.Now().Add(8 * time.Hour)}
	mu.Unlock()
	writeJSON(w, 200, map[string]any{"token": tok, "username": in.Username, "role": role, "id": id})
}

func logout(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	mu.Lock()
	delete(sessions, tok)
	mu.Unlock()
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func myAccount(w http.ResponseWriter, r *http.Request) {
	s := sessionOf(r)
	var no, name string
	var bal int64
	err := db.QueryRow("SELECT account_no,name,balance FROM customers WHERE id=?", s.UserID).Scan(&no, &name, &bal)
	if err != nil {
		writeErr(w, 404, "ไม่พบบัญชี")
		return
	}
	writeJSON(w, 200, map[string]any{"account_no": no, "name": name, "balance": bal})
}

func listAccounts(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query("SELECT id,account_no,name,balance FROM customers ORDER BY id")
	if err != nil {
		writeErr(w, 500, "อ่านข้อมูลไม่สำเร็จ")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, bal int64
		var no, name string
		rows.Scan(&id, &no, &name, &bal)
		out = append(out, map[string]any{"user_id": id, "account_no": no, "name": name, "balance": bal})
	}
	writeJSON(w, 200, out)
}

func topup(w http.ResponseWriter, r *http.Request) {
	s := sessionOf(r)
	var in struct {
		UserID int64 `json:"user_id"` // id ของลูกค้า (แอดมินเติมให้คนอื่น)
		Amount int64 `json:"amount"`
	}
	if !decode(w, r, &in) {
		return
	}
	if s.Role == "customer" {
		in.UserID = s.UserID // ลูกค้าเติมได้เฉพาะบัญชีตัวเอง
	}
	if in.Amount <= 0 || in.Amount > 10_000_000 {
		writeErr(w, 400, "จำนวนเงินไม่ถูกต้อง")
		return
	}
	tx, err := db.Begin()
	if err != nil {
		writeErr(w, 500, "ระบบขัดข้อง")
		return
	}
	defer tx.Rollback()
	res, err := tx.Exec("UPDATE customers SET balance=balance+? WHERE id=? AND active=1", in.Amount, in.UserID)
	if err != nil {
		writeErr(w, 500, "ระบบขัดข้อง")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeErr(w, 404, "ไม่พบบัญชี")
		return
	}
	var bal int64
	tx.QueryRow("SELECT balance FROM customers WHERE id=?", in.UserID).Scan(&bal)
	if _, err = tx.Exec(`INSERT INTO bank_transactions(customer_id,type,amount,status,balance_after)
		VALUES(?,'topup',?,'success',?)`, in.UserID, in.Amount, bal); err != nil {
		writeErr(w, 500, "บันทึกรายการไม่สำเร็จ")
		return
	}
	if err = tx.Commit(); err != nil {
		writeErr(w, 500, "ระบบขัดข้อง")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "balance": bal})
}

func pay(w http.ResponseWriter, r *http.Request) {
	s := sessionOf(r)
	var in struct {
		Code   string `json:"code"`
		PIN    string `json:"pin"`
		Amount int64  `json:"amount"` // สตางค์ ลูกค้าแก้ได้ (หน้าเว็บเติมยอดใบเสร็จให้เป็นค่าเริ่มต้น)
	}
	if !decode(w, r, &in) {
		return
	}
	o, ok := parseCode(in.Code)
	if !ok {
		writeErr(w, 400, "โค้ดไม่ถูกต้อง")
		return
	}
	if in.Amount <= 0 {
		writeErr(w, 400, "จำนวนเงินไม่ถูกต้อง")
		return
	}
	var ph string
	db.QueryRow("SELECT pin_hash FROM customers WHERE id=?", s.UserID).Scan(&ph)
	if bcrypt.CompareHashAndPassword([]byte(ph), []byte(in.PIN)) != nil {
		writeErr(w, 401, "PIN ไม่ถูกต้อง")
		return
	}

	tx, err := db.Begin()
	if err != nil {
		writeErr(w, 500, "ระบบขัดข้อง")
		return
	}
	defer tx.Rollback()

	// ยอดที่ต้องจ่ายอ่านจากตาราง orders ไม่เชื่อยอดใน QR
	var total int64
	var status, wstatus string
	err = tx.QueryRow("SELECT total,status,weight_status FROM orders WHERE id=?", o.OrderID).Scan(&total, &status, &wstatus)
	if err == sql.ErrNoRows {
		writeErr(w, 404, "ไม่พบใบสั่งซื้อ")
		return
	}
	if err != nil {
		writeErr(w, 500, "ระบบขัดข้อง")
		return
	}
	if status != "open" {
		writeErr(w, 409, "ใบสั่งซื้อนี้ปิดแล้ว (ชำระครบหรือถูกยกเลิก)")
		return
	}
	if total <= 0 || o.Amount != total {
		writeErr(w, 400, "โค้ดไม่ตรงกับใบสั่งซื้อ")
		return
	}
	if wstatus != "pass" && wstatus != "overridden" {
		writeErr(w, 409, "ใบสั่งซื้อนี้ยังไม่ผ่านการตรวจน้ำหนัก")
		return
	}

	// จ่ายได้หลายครั้ง แต่รวมกันต้องไม่เกินยอดในใบสั่งซื้อ
	var paidSoFar int64
	tx.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM bank_transactions
		WHERE order_id=? AND type='payment' AND status='success'`, o.OrderID).Scan(&paidSoFar)
	remaining := total - paidSoFar
	if in.Amount > remaining {
		writeJSON(w, 400, map[string]any{"error": "ยอดเกินกว่าที่ต้องชำระ", "remaining": remaining})
		return
	}

	// หักเงินแบบอะตอมมิก: หักได้เฉพาะเมื่อยอดพอ
	res, err := tx.Exec("UPDATE customers SET balance=balance-? WHERE id=? AND balance>=?", in.Amount, s.UserID, in.Amount)
	if err != nil {
		writeErr(w, 500, "ระบบขัดข้อง")
		return
	}
	n, _ := res.RowsAffected()
	var bal int64
	tx.QueryRow("SELECT balance FROM customers WHERE id=?", s.UserID).Scan(&bal)

	st, reason := "success", ""
	if n == 0 {
		st, reason = "failed", "ยอดเงินไม่พอ"
	}
	ins, err := tx.Exec(`INSERT INTO bank_transactions(customer_id,type,amount,order_id,status,reason,balance_after)
		VALUES(?,'payment',?,?,?,NULLIF(?,''),?)`, s.UserID, in.Amount, o.OrderID, st, reason, bal)
	if err != nil {
		writeErr(w, 500, "บันทึกรายการไม่สำเร็จ")
		return
	}
	id, _ := ins.LastInsertId()
	// จ่ายครบแล้ว → ปิดใบสั่งซื้อ (ร้านเห็นสถานะ paid จากตาราง orders ได้เลย)
	if st == "success" && paidSoFar+in.Amount >= total {
		if _, err = tx.Exec(`UPDATE orders SET status='paid', paid_at=datetime('now','localtime'), payment_ref=?
			WHERE id=? AND status='open'`, "BANK-"+strconv.FormatInt(id, 10), o.OrderID); err != nil {
			writeErr(w, 500, "อัปเดตใบสั่งซื้อไม่สำเร็จ")
			return
		}
	}
	if err = tx.Commit(); err != nil {
		writeErr(w, 500, "ระบบขัดข้อง")
		return
	}
	if st == "failed" {
		writeJSON(w, http.StatusPaymentRequired, map[string]any{"error": reason, "tx_id": id})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok": true, "tx_id": id, "ref": "ORD-" + strconv.FormatInt(o.OrderID, 10), "amount": in.Amount,
		"merchant": o.Merchant, "balance_after": bal, "remaining_after": remaining - in.Amount,
	})
}

type Tx struct {
	ID           int64  `json:"id"`
	Type         string `json:"type"`
	Amount       int64  `json:"amount"`
	Ref          string `json:"ref"`
	Status       string `json:"status"`
	Reason       string `json:"reason,omitempty"`
	BalanceAfter *int64 `json:"balance_after,omitempty"` // แคชเชียร์ไม่เห็นยอดบัญชี
	CreatedAt    string `json:"created_at"`
}

func transactions(w http.ResponseWriter, r *http.Request) {
	s := sessionOf(r)
	q := `SELECT id,type,amount,
	        CASE WHEN order_id IS NULL THEN 'TOPUP' ELSE 'ORD-'||order_id END,
	        status,COALESCE(reason,''),balance_after,created_at
	      FROM bank_transactions WHERE 1=1`
	args := []any{}
	switch s.Role {
	case "customer":
		q += " AND customer_id=?"
		args = append(args, s.UserID)
	case "cashier":
		q += " AND type='payment'"
	}
	if kw := r.URL.Query().Get("q"); kw != "" {
		q += " AND ('ORD-'||COALESCE(order_id,'')) LIKE ?"
		args = append(args, "%"+kw+"%")
	}
	q += " ORDER BY id DESC LIMIT 200"

	rows, err := db.Query(q, args...)
	if err != nil {
		writeErr(w, 500, "อ่านข้อมูลไม่สำเร็จ")
		return
	}
	defer rows.Close()
	out := []Tx{}
	for rows.Next() {
		var t Tx
		var bal int64
		rows.Scan(&t.ID, &t.Type, &t.Amount, &t.Ref, &t.Status, &t.Reason, &bal, &t.CreatedAt)
		if s.Role != "cashier" {
			t.BalanceAfter = &bal
		}
		out = append(out, t)
	}
	writeJSON(w, 200, out)
}

// แอดมินสร้างใบสั่งซื้อทดสอบ (ผ่านการตรวจน้ำหนักแล้ว) พร้อมโค้ดสำหรับทำ QR
// ของจริง: เครื่อง Self-Checkout สร้าง orders เอง แล้วทำ QR จาก orders.id และ orders.total
func testOrder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Amount int64 `json:"amount"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Amount <= 0 || in.Amount > 10_000_000 {
		writeErr(w, 400, "จำนวนเงินไม่ถูกต้อง")
		return
	}
	res, err := db.Exec("INSERT INTO orders(subtotal,total,weight_status) VALUES(?,?,'pass')", in.Amount, in.Amount)
	if err != nil {
		writeErr(w, 500, "สร้างใบสั่งซื้อไม่สำเร็จ")
		return
	}
	id, _ := res.LastInsertId()
	code := "SCPAY1|" + strconv.FormatInt(id, 10) + "|" + strconv.FormatInt(in.Amount, 10) + "|" + merchantName
	writeJSON(w, 200, map[string]any{"order_id": id, "code": code})
}

func main() {
	initDB()

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", login)
	mux.HandleFunc("POST /api/logout", auth()(logout))
	mux.HandleFunc("GET /api/account", auth("customer")(myAccount))
	mux.HandleFunc("GET /api/accounts", auth("admin")(listAccounts))
	mux.HandleFunc("POST /api/topup", auth("customer", "admin")(topup))
	mux.HandleFunc("POST /api/pay", auth("customer")(pay))
	mux.HandleFunc("GET /api/transactions", auth("customer", "cashier", "admin")(transactions))
	mux.HandleFunc("POST /api/test-orders", auth("admin")(testOrder))
	mux.Handle("/", http.FileServer(http.Dir("static")))

	addr := ":8091"
	log.Println("mock bank listening on", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
