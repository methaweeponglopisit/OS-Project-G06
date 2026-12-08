**โหลดโค้ดจาก branch Bank**

git clone -b Bank https://github.com/methaweeponglopisit/OS-Project-G06.git
cd OS-Project-G06

**เตรียมก่อน (ครั้งแรกครั้งเดียว)**

git config --global user.name "ชื่อคุณ"
git config --global user.email "อีเมลที่ใช้กับ GitHub"

**Pull & Push**
git pull origin Bank   # 1. ดึงก่อน
<!-- ...แก้โค้ด... -->
git add .              # 2. เก็บการเปลี่ยนแปลง
git commit -m "..."    # 3. commit
git pull origin Bank   # 4. ดึงอีกรอบเผื่อมีคน push ระหว่างนั้น
git push origin Bank   # 5. ส่งขึ้น

**รัน**

go run .
เปิดเบราว์เซอร์ที่ http://localhost:8091

QR Code: SCPAY1|1|3500|Self-Checkout Pi