# Mole Desktop for Windows — Bản Thiết Kế Chi Tiết (v2)

**Ngày cập nhật:** 2026-12-10  
**Thư mục dự án đề xuất:** `C:\Users\Admin\.gemini\antigravity\scratch\mole-desktop`  
**Mã nguồn gốc:** `https://github.com/tw93/Mole` (nhánh `windows`, giấy phép GPL-3.0)

---

## 1. Mục đích & Bối cảnh

Xây dựng một ứng dụng desktop Windows hoàn chỉnh, có giao diện cửa sổ trực quan, bộ cài đặt thân thiện, chạy nền ở khay hệ thống (System Tray), hỗ trợ lịch tự động dọn an toàn, tự động cập nhật qua GitHub Releases và tăng cường bảo mật — biên dịch trực tiếp từ mã nguồn mở `tw93/mole` (`windows` branch) để người dùng và bạn bè sử dụng lâu dài.

---

## 2. Mục tiêu, Ngoài phạm vi & Điều cần tránh

### Mục tiêu (Goals)
- **Đủ 100% tính năng `tw93/mole` bản Windows:** Trọn bộ 7 module (**Status**, **Clean**, **Uninstall**, **Analyze**, **Optimize**, **Purge**, **Installer**) + **History** + **Whitelist** + **Cài đặt & Chẩn đoán**.
- **Build 100% từ mã nguồn gốc & làm rối mã bằng `garble`:** Biên dịch `MoleDesktop.exe`, `analyze.exe` và `status.exe` thuần Go (`CGO_ENABLED=0`) với `garble -literals -tiny` trong bản release.
- **Bảo mật vận hành nhiều lớp:** Kiểm tra toàn vẹn SHA-256 cho toàn bộ binary & PowerShell engine trước khi thực thi (chống bị chèn/sửa script khi chạy quyền Admin), xác thực token cục bộ, không nhúng bất kỳ bí mật/GitHub Token nào vào app.
- **Chạy nền gọn nhẹ ở System Tray & Lập lịch tự động dọn an toàn:** Hỗ trợ thu nhỏ xuống khay hệ thống, khởi động cùng Windows (không hiện UAC làm phiền), tự động dọn rác cấp User theo lịch tôn trọng `whitelist.txt`.
- **Auto-update qua GitHub Releases & Telemetry minh bạch:** Kiểm tra cập nhật qua GitHub Releases kèm xác minh SHA-256 bắt buộc; ghi thống kê/lỗi đã ẩn danh cục bộ + báo lỗi 1-click lên GitHub Issues + ô cấu hình Webhook tùy chọn.
- **Cài đặt siêu dễ cho bạn bè:** Đóng gói bằng **Inno Setup** thành 1 file `MoleDesktop-Setup.exe` (cài theo user không cần Admin, tạo sẵn shortcut Desktop/Start Menu & gỡ cài đặt chuẩn Windows), đồng thời xuất bản `MoleDesktop-win64.zip` portable + `checksums.txt` sẵn sàng đăng lên GitHub Releases.

### Ngoài phạm vi (Non-Goals)
- Không build cho macOS hoặc Linux (chỉ Windows 10/11 x64).
- Không viết lại logic dọn rác/gỡ app/tối ưu PowerShell của Mole sang Go.
- Không mua chứng chỉ ký số thương mại (ứng dụng cá nhân chưa ký số; hướng dẫn bạn bè bấm *More info → Run anyway* nếu Windows SmartScreen hiện cảnh báo).
- Không chạy tự động các thao tác nguy hiểm (`Uninstall`, `Purge`, `Optimize`, `Clean --system`) theo lịch ngầm.

### Điều tuyệt đối tránh (Anti-Goals)
- **Xóa nhầm dữ liệu nhạy cảm:** Bỏ qua `Test-ProtectedPath`, `ProtectedApps` hoặc `whitelist.txt`, hoặc xóa thủ công không có preview + xác nhận.
- **Nhúng GitHub PAT / bí mật vào binary** để gửi telemetry.
- **Bật UAC phiền toái mỗi lần khởi động Windows** hoặc hard-kill tiến trình `msiexec`/`sfc`/`dism` đang chạy dở.
- **Thực thi script PowerShell đã bị chỉnh sửa trái phép** trong thư mục cài đặt.

---

## 3. Ràng buộc kỹ thuật

- **Hệ điều hành đích:** Windows 10/11 x64 có sẵn **PowerShell 5.1** và **Microsoft Edge WebView2 Runtime** (máy build đã xác nhận có WebView2 v158.0.4370.61). Giả định tài khoản người dùng Windows cá nhân chuẩn (split-token local Administrator khi nâng quyền UAC, giống hành vi gốc của Mole CLI; không hỗ trợ chuyển hồ sơ `%USERPROFILE%` sang một tài khoản Admin tách biệt).
- **Công cụ trên máy build:** Cài **Go 1.24+**, **`garble`** (`go install mvdan.cc/garble@latest`), và **Inno Setup 6** (qua `winget`) một lần. Không cần `gcc`/`cl`, không cần Node.js/npm — toàn bộ Go build là **thuần Go (`CGO_ENABLED=0`)**.
- **Giấy phép:** Giữ nguyên **GPL-3.0** (`LICENSE` + ghi nhận nguồn `tw93/Mole`).
- **Tương thích cấu hình với Mole CLI:** Dùng chung `%USERPROFILE%\.config\mole\whitelist.txt`, `purge_paths.txt`, `operations.log`, `clean-list.txt`; lưu cài đặt desktop tại `%USERPROFILE%\.config\mole\desktop.json` và telemetry cục bộ tại `%USERPROFILE%\.config\mole\telemetry.jsonl`.

---

## 4. Phương án kiến trúc đã chọn

**Hướng A (Đã chọn): Thuần Go (`CGO_ENABLED=0`) + Edge WebView2 + `garble` + Engine `tw93/mole` Windows + Inno Setup**
- *Lý do chọn:* Go biên dịch thẳng ra mã máy native x64 nên chống dịch ngược thực chất tốt hơn IL của .NET + ConfuserEx 2, đồng thời ít bị Windows Defender báo nhầm virus hơn khi gửi cho bạn bè; không cần cài runtime phụ (Node/.NET SDK/Python) trên máy bạn bè; biên dịch trọn bộ `MoleDesktop.exe`, `analyze.exe`, `status.exe` bằng cùng một toolchain Go + `garble`.

---

## 5. Kiến trúc & Thiết kế Chi tiết

### 5.1 Cấu trúc mã nguồn & Đầu ra phát hành

```text
mole-desktop/
├── LICENSE                         # GPL-3.0
├── README.md                       # Hướng dẫn build, cấu hình repo GitHub & sử dụng
├── build-config.json               # Cấu hình phát hành (app_version, github_repo, telemetry_webhook_url)
├── go.mod / go.sum                 # Go 1.24+ (CGO_ENABLED=0)
├── cmd/
│   └── mole-desktop/               # App GUI chính (-H=windowsgui)
│       ├── main.go                 # Single-instance mutex, server nội bộ, WebView2, tray & scheduler
│       ├── tray_windows.go         # Win32 Shell_NotifyIconW thuần Go (System Tray + menu + balloon)
│       ├── single_instance_windows.go # Named Mutex tránh mở trùng nhiều tiến trình + kích hoạt cửa sổ cũ
│       └── elevate_windows.go      # UAC relaunch ("runas") giữ nguyên tab (--tab=...)
├── internal/
│   ├── api/                        # HTTP + SSE server trên 127.0.0.1:0 (token, Origin, CSP)
│   ├── security/                   # Kiểm tra toàn vẹn SHA-256 (manifest nhúng vào binary) & path guard
│   ├── jobs/                       # Quản lý job bất đồng bộ, khóa mutating, Win32 Job Object & hủy hợp tác
│   ├── scheduler/                  # Lịch tự động dọn User-level (in-tray timer + HKCU Run startup)
│   ├── updater/                    # Kiểm tra GitHub Releases API, tải HTTPS, kiểm tra SHA-256, chạy bộ cài
│   ├── telemetry/                  # Ghi telemetry.jsonl đã ẩn danh, tổng hợp thống kê, tạo URL GitHub Issue, gửi webhook tùy chọn
│   ├── mole/                       # Adapter 7 module + History + Whitelist matcher (Go)
│   ├── config/                     # Đọc/ghi desktop.json & đường dẫn cấu hình Mole
│   └── ui/                         # go:embed frontend (HTML, CSS, vanilla ES modules, i18n vi/en)
├── upstream/
│   └── mole-windows/               # Mã nguồn nhánh windows của tw93/mole (cmd/analyze, cmd/status, bin/, lib/)
├── bridge/                         # PowerShell 5.1 JSON bridge gọi trực tiếp hàm trong upstream
│   ├── clean_bridge.ps1
│   ├── uninstall_bridge.ps1
│   ├── optimize_bridge.ps1
│   ├── purge_bridge.ps1
│   ├── installer_bridge.ps1
│   └── pick_folder.ps1
└── scripts/
    ├── generate-manifest.ps1       # Sinh SHA-256 manifest cho engine/ & bin/ trước khi build MoleDesktop.exe
    ├── installer.iss               # Script Inno Setup (song ngữ Việt/Anh, per-user, shortcuts, uninstaller)
    └── build-release.ps1           # Build garble + manifest + dist/MoleDesktop/ + .zip + Setup.exe + checksums.txt
```

**Đầu ra sẵn sàng đăng GitHub Releases (`dist/`):**
- `dist/MoleDesktop-Setup.exe` — Bộ cài đặt Inno Setup cho bạn bè (cài vào `%LOCALAPPDATA%\Programs\MoleDesktop`, không cần Admin).
- `dist/MoleDesktop-win64.zip` — Bản portable giải nén chạy ngay.
- `dist/checksums.txt` — Bảng băm SHA-256 chuẩn cho Auto-updater kiểm chứng.

### 5.2 Bảo mật & Làm rối mã nguồn (Security Hardening)

1. **Obfuscation bằng `garble` (bản Release):**
   - Biên dịch `bin/analyze.exe`, `bin/status.exe` và `MoleDesktop.exe` với `garble -literals -tiny build -ldflags="-s -w ..."`.
   - Bản phát triển (`-Dev` flag trong `build-release.ps1`) dùng `go build` thường để debug/test nhanh.
2. **Kiểm tra toàn vẹn SHA-256 (`internal/security`):**
   - Quy trình build chạy theo 2 pha: (Pha 1) Biên dịch `analyze.exe` & `status.exe` và copy `engine/` → tính SHA-256 toàn bộ file trong `bin/` và `engine/` ghi vào `internal/security/manifest.json`; (Pha 2) Nhúng `manifest.json` vào `MoleDesktop.exe` bằng `//go:embed` rồi mới build `MoleDesktop.exe` bằng `garble`.
   - Trước khi chạy bất kỳ binary/script nào (đặc biệt khi đang chạy quyền Admin), `MoleDesktop.exe` xác minh SHA-256 khớp tuyệt đối với manifest nhúng bên trong binary. Nếu phát hiện file bị sửa/thiếu → từ chối thực thi và cảnh báo người dùng (chế độ `-Dev` có thể tắt kiểm tra bằng biến môi trường build-time không tồn tại ở bản release).
3. **Bảo mật kênh WebView2 ↔ Local API:**
   - Lắng nghe `127.0.0.1:0`, token ngẫu nhiên 32-byte (`crypto/rand`) mỗi phiên, so sánh constant-time, kiểm tra `Origin`/`Host`, kèm header `Content-Security-Policy: default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'` và `X-Content-Type-Options: nosniff`.
   - Không truyền chuỗi ghép vào shell — mọi tham số đi qua argument array cố định hoặc file JSON tạm trong thư mục temp riêng của user.
4. **Quyền Admin do người dùng chủ động quyết định (On-demand Elevation) & Vòng đời phiên Admin:**
   - Khởi động bình thường & chạy nền ở System Tray luôn ở **Chế độ thường (User Mode)** — không hiện UAC làm phiền.
   - Các mục cần quyền Admin trong `Clean` (`System cleanup`) và `Optimize` (`TRIM`, `ARP`, `SFC`, `DISM`) bị khóa kèm huy hiệu **Admin** và nút 1-click **"Mở lại với quyền Admin"** (gọi `ShellExecuteW("runas")` truyền `--tab=<slug>` để mở lại đúng tab đang dùng).
   - Ở `Uninstall`, chạy được ngay ở chế độ thường (Windows tự hiện UAC cho trình gỡ hãng nếu cần) và báo rõ nếu thư mục thừa trong `Program Files` cần quyền Admin để dọn.
   - Có thêm tùy chọn trong **Cài đặt** (mặc định tắt): *"Tự xin quyền Admin khi mở app thủ công"* — chỉ áp dụng khi mở mới hoàn toàn (cold start) và **không** áp dụng cho cờ `--minimized` lúc khởi động cùng Windows; nếu đã có sẵn phiên User Mode đang chạy nền dưới khay hệ thống thì bấm icon Desktop sẽ hiện cửa sổ User Mode hiện có (nơi có sẵn nút nâng quyền 1-click).
   - **Vòng đời phiên Admin (nguyên tắc đặc quyền tối thiểu):** Phiên chạy với quyền Admin **không thu nhỏ xuống System Tray khi bấm `X`** (đóng cửa sổ là thoát hẳn phiên Admin, hiển thị rõ nhãn *"Phiên quyền Admin — đóng cửa sổ sẽ thoát"*), đồng thời **tạm tắt Scheduler chạy nền và 1-click Auto-Update** trong phiên Admin (nhắc quay lại User Mode để cập nhật bộ cài per-user).
   - **Tương tác Single-Instance khi nâng quyền:** Khi bấm "Mở lại với quyền Admin", bản User Mode giải phóng Named Mutex trước khi thoát (và bản elevated chờ mutex cũ nhả tối đa 5 giây) để chuyển tiếp mượt không bị chặn bởi Single-Instance.

### 5.3 System Tray & Lập lịch tự động dọn (`internal/scheduler`)

- **Single-Instance & System Tray (`tray_windows.go`):**
  - Dùng Windows Named Mutex (`Local\MoleDesktop_SingleInstance`) + thông điệp cửa sổ (Win32 registered message) để nếu user bấm icon Desktop lần 2 khi app đang ẩn dưới khay hệ thống thì tự hiện cửa sổ cũ lên thay vì mở 2 app.
  - Biểu tượng System Tray thuần Go (`Shell_NotifyIconW`, chỉ chạy ở chế độ User Mode) với menu chuột phải:
    - **Mở Mole Desktop** (double-click icon cũng mở)
    - **Quét dọn nhanh (Xem trước)** — mở cửa sổ thẳng vào tab `Clean` và tự chạy quét Dry-Run để người dùng xem trước rồi bấm xác nhận (giữ nhất quán tuyệt đối nguyên tắc không xóa thủ công khi chưa xem trước)
    - **Trạng thái lịch tự động** (hiển thị lần chạy kế tiếp + nút Tạm dừng/Bật)
    - **Thoát hoàn toàn**
  - Khi bấm nút `X` trên cửa sổ: nếu bật *"Thu nhỏ xuống khay hệ thống khi đóng cửa sổ"* (mặc định bật) → ẩn cửa sổ xuống tray (lần đầu hiện thông báo nhỏ để bạn bè biết). Nếu đang chạy tác vụ mutating và chọn **Thoát hoàn toàn** → hiện hộp thoại xác nhận giống quy tắc đóng an toàn.
- **Khởi động cùng Windows:** Ghi/xóa khóa `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` (`MoleDesktop` → `"<exe>" --minimized`) — không cần quyền Admin, khởi động yên lặng vào khay hệ thống.
- **Lịch tự động dọn an toàn:**
  - Chỉ chạy **`Clean` cấp User mặc định** (User temp/logs, Browser cache khi trình duyệt đóng, App cache, Dev cache — **không** chạy `--system`, **không** xóa Recycle Bin, **không** chạy Uninstall/Purge/Optimize), tôn trọng 100% `whitelist.txt` và `Test-ProtectedPath`.
  - Tần suất cấu hình trong **Cài đặt**: **Tắt** (mặc định lần đầu, hoặc bật gợi ý **Hàng tuần**), **Hàng ngày**, **Hàng tuần** (chọn thứ & giờ chạy, ví dụ Chủ Nhật 10:00). Nếu máy tắt vào giờ hẹn, lịch tự chạy bù sau khi máy mở lên 5 phút (tối đa 1 lần/chu kỳ).
  - Nếu người dùng đang chạy một tác vụ mutating thủ công khi tới giờ hẹn → hoãn lại 10 phút thay vì xung đột.
  - Ghi đầy đủ vào `operations.log` (`command: clean-scheduled`), cập nhật `last_scheduled_run` trong `desktop.json`, và hiện thông báo tray gọn gàng (*"Mole đã tự động dọn sạch 312 MB"*).

### 5.4 Auto-Update qua GitHub Releases (`internal/updater`)

- **Cấu hình nguồn:** Đọc `github_repo` (ví dụ `username/mole-desktop`, cấu hình tại `build-config.json` trước khi build — nếu để trống/chưa cấu hình thì UI hiển thị trạng thái *"Chưa cấu hình repo cập nhật"* một cách lịch sự).
- **Kiểm tra phiên bản:**
  - Gọi HTTPS `https://api.github.com/repos/<owner>/<repo>/releases/latest` (có User-Agent chuẩn, timeout 10s, hỗ trợ kiểm tra thủ công bằng nút **"Kiểm tra cập nhật"** và kiểm tra thụ động 1 lần/24h nếu user bật).
  - So sánh SemVer chặt chẽ — **từ chối hạ phiên bản (downgrade)**.
- **Phân biệt bản Cài đặt (Inno Setup) vs. bản Portable (`.zip`):**
  - Bộ cài Inno Setup ghi file dấu `.installed` trong thư mục cài đặt (`%LOCALAPPDATA%\Programs\MoleDesktop`).
  - **Với bản Cài đặt (chế độ User Mode):** Hỗ trợ 1-click **"Cập nhật & Khởi động lại"** — tải đúng 2 asset `MoleDesktop-Setup.exe` và `checksums.txt`, chỉ chấp nhận URL và mọi bước chuyển hướng (`302`) thuộc danh sách host HTTPS chính thức của GitHub Releases: `github.com`, `objects.githubusercontent.com`, `release-assets.githubusercontent.com`. Tải về `%LOCALAPPDATA%\Temp\MoleDesktop-Update\`, đối chiếu **SHA-256** chặt chẽ (sai hash → xóa ngay file và báo lỗi), kiểm tra không có mutating job đang chạy, rồi chạy `MoleDesktop-Setup.exe /SILENT /CLOSEAPPLICATIONS /RESTARTAPPLICATIONS` và thoát app hiện tại.
  - **Với bản Portable (`.zip`):** Chỉ **thông báo có bản mới** kèm ghi chú phát hành và nút mở thẳng trang GitHub Releases để người dùng tự tải bản `.zip` mới (không chạy `MoleDesktop-Setup.exe` để tránh tạo bản cài trùng thứ hai).

### 5.5 Telemetry & Chẩn đoán minh bạch (`internal/telemetry`)

- **Nguyên tắc riêng tư (Privacy-First):**
  - **Không bao giờ** thu thập tên file cá nhân, đường dẫn chứa tên user, danh sách app cá nhân hay nhúng GitHub Token. Mọi chuỗi lỗi đều đi qua bộ lọc ẩn danh thay thế `%USERPROFILE%` → `<USER>`, tên máy → `<HOST>`.
  - Có nút gạt bật/tắt rõ ràng trong **Cài đặt**:
    - `local_telemetry_enabled` (*"Ghi thống kê sử dụng & chẩn đoán cục bộ"*): mặc định bật.
    - `webhook_enabled` (*"Gửi thống kê ẩn danh tới máy chủ Webhook"*): **luôn mặc định tắt (`false`, opt-in rõ ràng)** kể cả khi `telemetry_webhook_url` được điền sẵn trong `build-config.json`; người dùng có thể xem, sửa hoặc xóa trắng Webhook URL trong Cài đặt.
- **Dữ liệu cục bộ (`%USERPROFILE%\.config\mole\telemetry.jsonl`):**
  - Lưu sự kiện dạng JSON Lines xoay vòng tự động (giới hạn tối đa 2 MB / 2.000 dòng): `app_start`, `feature_used`, `clean_completed` (số byte giải phóng, số mục, thời gian chạy), `scheduled_clean`, `update_checked`, `error_event` (mã lỗi đã ẩn danh + phiên bản app + OS build).
  - Hiển thị trực quan trong tab **Cài đặt & Chẩn đoán**: Tổng dung lượng đã dọn tích lũy, số lần dọn, lịch sử lỗi gần đây, nút **Xóa dữ liệu thống kê**.
- **Kết nối GitHub & Webhook tùy chọn:**
  - Nút **"Báo lỗi / Gửi phản hồi trên GitHub"** mở trình duyệt tới `https://github.com/<owner>/<repo>/issues/new?title=...&body=...` điền sẵn bản tóm tắt môi trường & lỗi đã ẩn danh (người dùng tự xem và bấm gửi trên GitHub).
  - Ô cấu hình **Telemetry Webhook URL** (chỉ cho phép HTTPS, mặc định trống; có thể cấu hình sẵn trong `build-config.json` nếu sau này bạn thêm Cloudflare Worker miễn phí).

### 5.6 Tóm tắt 7 module Mole + History + Whitelist + Cài đặt

*(Giữ nguyên toàn bộ thiết kế đã kiểm duyệt của 7 module cốt lõi và bổ sung tab Cài đặt & Chẩn đoán:)*
1. **Giám sát máy (`Status`):** `status.exe --watch --interval=1s` → SSE realtime (Health Score, CPU/RAM/Disk/Network/Battery, sparkline 60s, Top tiến trình).
2. **Dọn rác sâu (`Clean`):** `clean_bridge.ps1` → Quét xem trước (Dry-Run) theo từng nhóm + danh sách đường dẫn chi tiết + nút "Bảo vệ (Whitelist)" ngay từng dòng → xác nhận xóa vĩnh viễn + stream tiến trình.
3. **Gỡ ứng dụng (`Uninstall`):** `uninstall_bridge.ps1` → Danh sách Registry + Microsoft Store (tôn trọng cache 24h & `ProtectedApps`), lọc/tìm/sắp xếp → gỡ tuần tự + đẩy thư mục thừa đã xác minh vào Thùng rác.
4. **Phân tích ổ đĩa (`Analyze`):** `analyze.exe --json` + cờ `--recycle-json` tôn trọng cả `protect_windows.go` lẫn **`whitelist.txt`** (chặn xóa thư mục được bảo vệ & thư mục cha chứa nó) → thanh dung lượng, file lớn nhất, mở Explorer, thêm Whitelist.
5. **Tối ưu hệ thống (`Optimize`):** `optimize_bridge.ps1` → Dry-Run & chạy tối ưu (DNS, ARP, TRIM/Defrag, Startup viewer, Disk Health, Windows Update, tùy chọn SFC/DISM mặc định không tích).
6. **Dọn dự án Dev (`Purge`):** `purge_bridge.ps1` → Quản lý thư mục quét (`purge_paths.txt`) qua hộp thoại chọn thư mục Windows native, quét artifact (`node_modules`, `dist`, `venv`, `target`...), mặc định không chọn sẵn, giữ an toàn Git-tracked & nested repo.
7. **Bộ cài cũ (`Installer`):** `installer_bridge.ps1` → Tìm `.msi` xác thực trong `Downloads` ≥ 14 ngày tuổi, mặc định không chọn sẵn, đẩy vào Thùng rác.
8. **Danh sách bảo vệ (`Whitelist`) & Lịch sử (`History`):** Chỉnh sửa `whitelist.txt` chuẩn UTF-8 BOM + xem `operations.log` dạng bảng có lọc.
9. **Cài đặt & Chẩn đoán (`Settings`):** Ngôn ngữ (VN/EN), Giao diện (Dark/Light), System Tray & Khởi động cùng Windows, Lịch tự động dọn, Quyền Admin, Kiểm tra cập nhật GitHub Releases, Thống kê/Telemetry & Báo lỗi GitHub, Trạng thái kiểm tra toàn vẹn bảo mật (SHA-256).

### 5.7 Quản lý vòng đời tác vụ, chuyển tab & hủy an toàn

- **Chuyển tab** không hủy tác vụ đang chạy và không xóa kết quả preview (chỉ tạm dừng luồng SSE `Status` khi rời tab Giám sát).
- **Khóa mutating:** Tối đa 1 tác vụ thay đổi hệ thống chạy tại một thời điểm, hiển thị banner xuyên suốt các tab.
- **Hủy an toàn:** Tác vụ chỉ đọc (`Clean` dry-run, `Purge` scan, `Analyze`, `Optimize` dry-run) hủy ngay qua **Win32 Job Object** (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`); tác vụ mutating chỉ **hủy hợp tác** giữa các bước/hạng mục/app (không bao giờ giết ngang `msiexec`/`sfc`/`dism`).

---

## 6. Kiểm thử & Xác minh

- **Go unit & API tests (`go test ./...`):** Test xác thực token/Origin/CSP, khóa mutating, Win32 Job Object & hủy hợp tác, kiểm tra toàn vẹn SHA-256 (phát hiện file bị sửa), whitelist matcher (wildcard + cha/con), scheduler tính giờ chạy & hoãn khi xung đột, updater SemVer + kiểm tra SHA-256 (từ chối sai hash & downgrade), telemetry ẩn danh đường dẫn/user, cùng bộ test gốc của `cmd/analyze` (+ `--recycle-json`) & `cmd/status`.
- **Smoke test PowerShell bridge (chỉ đọc / Dry-Run):** Kiểm tra cả 5 bridge + `history.ps1 -Json` trả về JSON hợp lệ với đường dẫn tiếng Việt.
- **Kiểm thử bản đóng gói hoàn chỉnh:** Chạy `scripts/build-release.ps1` (build với `garble`, sinh `manifest.json`, đóng gói `MoleDesktop-Setup.exe`, `MoleDesktop-win64.zip`, `checksums.txt`), kiểm tra `MoleDesktop.exe` chạy thật (WebView2, System Tray icon, Single-Instance, kiểm tra toàn vẹn SHA-256 vượt qua, không nháy cửa sổ đen).

---

## 7. Phần để dành cho bước triển khai (Builder's Discretion)

- Chi tiết bảng màu CSS, icon SVG, icon `.ico`/`.syso` nhúng vào `.exe` và vẽ sparkline.
- Schema JSON chi tiết của từng bridge và bố cục file `installer.iss` (miễn đáp ứng per-user, song ngữ Việt/Anh, shortcuts và uninstaller).
- Cách chặn chạy `Main` khi dot-source `upstream/mole-windows/bin/*.ps1` (miễn giữ nguyên hành vi CLI gốc).
- Chu kỳ polling nội bộ của scheduler (ví dụ kiểm tra lịch mỗi 60 giây).

---

## 8. Tổng hợp các quyết định mặc định do Agent đề xuất (để bạn kiểm tra)

1. **Stack bảo mật tối ưu:** Thuần Go + Edge WebView2 + **`garble`** (chống dịch ngược tốt hơn & ít bị Windows Defender báo nhầm trên máy bạn bè hơn ConfuserEx 2) + **kiểm tra toàn vẹn SHA-256 nhúng trong binary** cho toàn bộ `bin/` và `engine/`.
2. **Quyền Admin theo yêu cầu (On-demand):** Mặc định mở app & chạy nền ở **Chế độ thường** (không hiện UAC làm phiền); cung cấp nút 1-click **"Mở lại với quyền Admin"** giữ nguyên tab đang dùng + tùy chọn bật tự hỏi Admin khi mở thủ công trong Cài đặt.
3. **Lịch tự động dọn an toàn:** Chỉ dọn nhóm `Clean` cấp User tôn trọng `whitelist.txt` (không tự xóa Recycle Bin / Uninstall / Purge / Optimize), mặc định **Tắt** cho đến khi người dùng bật trong Cài đặt.
4. **GitHub-only Auto-Update & Telemetry:** Auto-update qua **GitHub Releases + bắt buộc khớp SHA-256** (cấu hình tên repo trong `build-config.json` trước khi build); Telemetry lưu cục bộ đã ẩn danh + nút 1-click báo lỗi lên **GitHub Issues** + ô Webhook tùy chọn (tuyệt đối không nhúng GitHub Token).
5. **Bộ cài đặt bạn bè:** Xuất song song **`MoleDesktop-Setup.exe`** (Inno Setup, cài theo user không cần Admin, hỗ trợ tiếng Việt) và **`MoleDesktop-win64.zip`** portable + `checksums.txt`.
