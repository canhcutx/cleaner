# Mole Desktop for Windows

**Mole Desktop** là ứng dụng dọn dẹp, gỡ cài đặt, phân tích ổ đĩa và tối ưu Windows 10/11 (x64) với giao diện song ngữ Việt/Anh, chạy nền System Tray, lịch tự động dọn an toàn và cơ chế kiểm tra toàn vẹn SHA-256 — được biên dịch trực tiếp từ mã nguồn mở [`tw93/Mole`](https://github.com/tw93/Mole) (nhánh `windows`).

**Mole Desktop** is a native Windows 10/11 (x64) desktop application built on [`tw93/Mole`](https://github.com/tw93/Mole) (`windows` branch), combining all 7 Mole modules, History, Whitelist, System Tray, safe user-level scheduled cleaning, GitHub Releases auto-update, and SHA-256 integrity verification.

---

## Tính năng chính / Key Features

- **7 module Mole đầy đủ / All 7 Mole Modules:**
  - **Status:** Giám sát CPU, RAM, Disk, Network, Battery & Top tiến trình theo thời gian thực (`status.exe --watch`).
  - **Clean:** Dọn cache & file rác theo nhóm kèm xem trước (`clean-list.txt`) và nút bảo vệ từng dòng (`whitelist.txt`).
  - **Uninstall:** Quét ứng dụng Registry & Microsoft Store, gỡ tuần tự và dọn thư mục thừa vào Thùng rác.
  - **Analyze:** Phân tích dung lượng ổ đĩa (`analyze.exe --json`), chặn xóa mục được bảo vệ & thư mục cha chứa mục trong Whitelist (`--recycle-json`).
  - **Optimize:** Kiểm tra sức khỏe hệ thống, tối ưu DNS/Network/Disk/Startup (tùy chọn `SFC`/`DISM` mặc định không tích).
  - **Purge:** Quét và xóa artifact dự án dev (`node_modules`, `dist`, `venv`, `target`...), mặc định không chọn sẵn.
  - **Installer:** Tìm tệp cài đặt `.msi` cũ (>= 14 ngày) trong `Downloads` để chuyển vào Thùng rác.
- **Bảo mật & Toàn vẹn / Security & Integrity:**
  - Biên dịch thuần Go (`CGO_ENABLED=0`) với `garble -literals -tiny`.
  - Bảng băm SHA-256 nhúng trong `MoleDesktop.exe` (`internal/security/manifest.json`) xác thực toàn bộ `bin/` và `engine/` trước khi chạy bất kỳ tiến trình con nào.
  - Khởi chạy ở chế độ User Mode (không UAC phiền toái); nút nâng quyền Admin theo yêu cầu 1-click và phiên Admin luôn thoát hẳn khi đóng cửa sổ.
- **System Tray & Lập lịch an toàn / System Tray & Safe Scheduler:**
  - Thu nhỏ xuống khay hệ thống, khởi động cùng Windows (`--minimized`), tự động dọn rác cấp User theo lịch (mặc định tắt).
- **Auto-Update & Telemetry minh bạch / Auto-Update & Privacy-First Telemetry:**
  - Kiểm tra bản phát hành qua GitHub Releases (`github_repo` trong `build-config.json`), xác thực redirect host & SHA-256 `checksums.txt`.
  - Telemetry ẩn danh đường dẫn/tên máy lưu cục bộ; Webhook mặc định tắt (`false`); không nhúng bất kỳ token/bí mật nào.

---

## Hướng dẫn cho người dùng cuối / End-User Guide

### 1. Cài đặt hoặc chạy bản Portable / Installer vs Portable
- **Bản cài đặt (`MoleDesktop-Setup.exe`):** Cài vào `%LOCALAPPDATA%\Programs\MoleDesktop` (không cần quyền Admin), tạo shortcut Desktop/Start Menu, ghi tệp dấu `.installed` để hỗ trợ cập nhật tự động 1-click.
- **Bản Portable (`MoleDesktop-win64.zip`):** Giải nén toàn bộ thư mục `MoleDesktop\` và chạy `MoleDesktop.exe` (giữ nguyên thư mục `bin\` và `engine\` đi kèm). Khi có bản mới, ứng dụng sẽ thông báo kèm liên kết tải bản `.zip` mới từ GitHub Releases.

### 2. Lưu ý về Windows SmartScreen (quan trọng khi gửi cho bạn bè)
Vì đây là phần mềm mã nguồn mở cá nhân **chưa ký số thương mại (Authenticode)**, lần đầu chạy `MoleDesktop-Setup.exe` hoặc `MoleDesktop.exe`, Windows Defender SmartScreen có thể hiển thị hộp thoại *"Windows protected your PC"*:
1. Nhấn **More info** (Thông tin thêm).
2. Nhấn **Run anyway** (Vẫn chạy).

*(Always verify the SHA-256 checksum of `MoleDesktop-Setup.exe` or `MoleDesktop-win64.zip` against `checksums.txt` on the Releases page.)*

---

## Hướng dẫn Build từ mã nguồn / Build from Source

### Yêu cầu công cụ / Prerequisites (Windows 10/11 x64)
- **Go 1.26+** (`CGO_ENABLED=0`, không cần `gcc` hay Node.js)
- **`garble`:** `go install mvdan.cc/garble@latest`
- **`go-winres`:** `go install github.com/tc-hib/go-winres@latest`
- **Inno Setup 6** (ví dụ qua `winget install -e --id JRSoftware.InnoSetup`)
- **Microsoft Edge WebView2 Runtime** (có sẵn trên Windows 10/11 hiện đại)

### Cấu hình phát hành / Release Configuration (`build-config.json`)
Chỉnh sửa `build-config.json` trước khi build:
```json
{
  "app_version": "1.0.0",
  "github_repo": "your-username/mole-desktop",
  "telemetry_webhook_url": ""
}
```
- `app_version`: Phiên bản SemVer nhúng vào binary và bộ cài Inno Setup.
- `github_repo`: Repo GitHub dạng `owner/repo` dùng cho Auto-Update và nút báo lỗi GitHub Issues (để trống `""` nếu chưa dùng GitHub Releases).
- `telemetry_webhook_url`: URL HTTPS tùy chọn (vẫn mặc định tắt `webhook_enabled: false` trên máy người dùng cho đến khi người dùng tự bật).

### Chạy kiểm thử / Run Tests
```powershell
# 1. Go unit & API tests
go test -count=1 ./...

# 2. Upstream Mole CLI tests (cmd/analyze + --recycle-json, cmd/status)
Push-Location upstream\mole-windows
go test -count=1 ./cmd/analyze/... ./cmd/status/...
Pop-Location

# 3. Read-only PowerShell 5.1 bridge & Vietnamese Unicode smoke tests
powershell -ExecutionPolicy Bypass -File .\scripts\smoke-test-bridges.ps1
```

### Build bản Release hoàn chỉnh / Full Release Build
```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\build-release.ps1
```
Script thực hiện quy trình 2 pha nghiêm ngặt:
1. Biên dịch `dist\MoleDesktop\bin\analyze.exe` và `status.exe` bằng `garble -literals -tiny`.
2. Copy `upstream\mole-windows\{bin,lib}` và `bridge\` vào `dist\MoleDesktop\engine\`, kèm `LICENSE` và `README.txt`.
3. Chạy `scripts\generate-manifest.ps1` để băm SHA-256 toàn bộ `bin/` và `engine/` vào `internal\security\manifest.json`.
4. Nhúng icon (`go-winres`) và biên dịch `dist\MoleDesktop\MoleDesktop.exe` bằng `garble -literals -tiny` (sau đó tự khôi phục `internal\security\manifest.json` về `{"files":{}}` để giữ sạch Git).
5. Đóng gói `dist\MoleDesktop-win64.zip`, biên dịch `dist\MoleDesktop-Setup.exe` bằng `ISCC.exe scripts\installer.iss`, và tạo `dist\checksums.txt`.

> Để build nhanh phục vụ phát triển không qua `garble`:
> `powershell -ExecutionPolicy Bypass -File .\scripts\build-release.ps1 -Dev`

---

## Thiết lập GitHub Releases cho Auto-Update / GitHub Releases Setup

Bộ tự cập nhật (`internal/updater`) tải trực tiếp từ GitHub Releases (`github.com`, `objects.githubusercontent.com`, `release-assets.githubusercontent.com`) và yêu cầu **đúng tên tệp asset** sau trong mỗi bản Release:
1. Đặt `github_repo` trong `build-config.json` (ví dụ `"myname/mole-desktop"`).
2. Chạy `.\scripts\build-release.ps1`.
3. Tạo Git tag và GitHub Release mới (ví dụ tag `v1.0.1`), sau đó tải lên đúng 3 tệp từ `dist\`:
   - `MoleDesktop-Setup.exe`
   - `MoleDesktop-win64.zip`
   - `checksums.txt`

Ứng dụng sẽ từ chối mọi redirect sang tên miền khác hoặc tệp không khớp SHA-256 trong `checksums.txt`.

---

## Giấy phép & Ghi nhận nguồn / License & Attribution

- Giấy phép: **GNU General Public License v3.0 (GPL-3.0)** — xem tệp [`LICENSE`](LICENSE).
- Mã nguồn nền tảng: [`tw93/Mole`](https://github.com/tw93/Mole) (nhánh `windows`).
