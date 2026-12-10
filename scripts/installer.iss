; Mole Desktop for Windows - Inno Setup 6 Installer Script
; Per-user installation (no UAC required), bilingual Vietnamese/English UI,
; .installed marker for auto-updater mode detection, Desktop & Start Menu shortcuts,
; optional HKCU Run (--minimized), and silent auto-update support.

#ifndef AppVersion
  #define AppVersion "1.0.0"
#endif
#ifndef AppNumericVersion
  #define AppNumericVersion AppVersion
#endif
#ifndef SourceDir
  #define SourceDir "..\dist\MoleDesktop"
#endif
#ifndef OutputDir
  #define OutputDir "..\dist"
#endif
#ifndef IconFile
  #define IconFile "..\cmd\mole-desktop\app_icon.ico"
#endif
#ifndef LicenseFile
  #define LicenseFile "..\LICENSE"
#endif

[Setup]
AppId={{D6E94B8C-3E5B-4B7A-9F2C-5E48A3E0D11F}
AppName=Mole Desktop
AppVersion={#AppVersion}
AppVerName=Mole Desktop {#AppVersion}
AppPublisher=Mole Desktop (GPL-3.0 / tw93/Mole)
AppPublisherURL=https://github.com/tw93/Mole
DefaultDirName={localappdata}\Programs\MoleDesktop
DefaultGroupName=Mole Desktop
AllowNoIcons=yes
LicenseFile={#LicenseFile}
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir={#OutputDir}
OutputBaseFilename=MoleDesktop-Setup
SetupIconFile={#IconFile}
UninstallDisplayIcon={app}\MoleDesktop.exe
UninstallDisplayName=Mole Desktop
VersionInfoVersion={#AppNumericVersion}
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
ShowLanguageDialog=yes
CloseApplications=yes
CloseApplicationsFilter=*.exe,*.ps1
RestartApplications=yes

[Languages]
Name: "vi"; MessagesFile: "compiler:Default.isl"
Name: "en"; MessagesFile: "compiler:Default.isl"

[LangOptions]
vi.LanguageName=Tiếng Việt
vi.LanguageID=$042A
en.LanguageName=English
en.LanguageID=$0409

[Messages]
vi.SetupAppTitle=Cài đặt Mole Desktop
vi.SetupWindowTitle=Cài đặt - %1
vi.UninstallAppTitle=Gỡ cài đặt
vi.UninstallAppFullTitle=Gỡ cài đặt %1
vi.InformationTitle=Thông tin
vi.ConfirmTitle=Xác nhận
vi.ErrorTitle=Lỗi
vi.ExitSetupTitle=Thoát trình cài đặt
vi.ExitSetupMessage=Quá trình cài đặt chưa hoàn tất. Nếu thoát ngay bây giờ, chương trình sẽ không được cài đặt.%n%nBạn có thể chạy lại trình cài đặt vào lúc khác.%n%nThoát trình cài đặt?
vi.ButtonBack=< &Quay lại
vi.ButtonNext=&Tiếp tục >
vi.ButtonInstall=&Cài đặt
vi.ButtonOK=OK
vi.ButtonCancel=Hủy
vi.ButtonYes=&Có
vi.ButtonNo=&Không
vi.ButtonFinish=&Hoàn tất
vi.ButtonBrowse=&Chọn...
vi.ButtonNewFolder=&Tạo thư mục mới
vi.SelectLanguageTitle=Chọn ngôn ngữ cài đặt
vi.SelectLanguageLabel=Chọn ngôn ngữ sử dụng trong quá trình cài đặt:
vi.ClickNext=Nhấn Tiếp tục để cài đặt, hoặc Hủy để thoát.
vi.BrowseDialogTitle=Chọn thư mục
vi.BrowseDialogLabel=Chọn thư mục trong danh sách bên dưới rồi nhấn OK.
vi.NewFolderName=Thư mục mới
vi.WelcomeLabel1=Chào mừng bạn đến với trình cài đặt [name]
vi.WelcomeLabel2=Trình cài đặt sẽ đưa [name/ver] lên máy tính của bạn.%n%nBạn nên đóng các ứng dụng đang chạy khác trước khi tiếp tục.
vi.WizardLicense=Thỏa thuận giấy phép (GPL-3.0)
vi.LicenseLabel=Vui lòng đọc kỹ thông tin giấy phép bên dưới trước khi tiếp tục.
vi.LicenseLabel3=Vui lòng đọc thỏa thuận giấy phép bên dưới. Bạn phải đồng ý điều khoản trước khi tiếp tục cài đặt.
vi.LicenseAccepted=Tôi &đồng ý với thỏa thuận này
vi.LicenseNotAccepted=Tôi &không đồng ý
vi.WizardSelectDir=Chọn thư mục cài đặt
vi.SelectDirDesc=Bạn muốn cài đặt [name] vào đâu?
vi.SelectDirLabel3=Trình cài đặt sẽ cài [name] vào thư mục bên dưới (không cần quyền Admin).
vi.SelectDirBrowseLabel=Nhấn Tiếp tục để tiến hành, hoặc nhấn Chọn... để đổi thư mục khác.
vi.DiskSpaceMBLabel=Cần ít nhất [mb] MB dung lượng đĩa trống.
vi.WizardSelectTasks=Tùy chọn bổ sung
vi.SelectTasksDesc=Các tác vụ bổ sung cần thực hiện
vi.SelectTasksLabel2=Chọn các tùy chọn bạn muốn thực hiện khi cài đặt [name], sau đó nhấn Tiếp tục.
vi.WizardSelectProgramGroup=Chọn thư mục Start Menu
vi.SelectStartMenuFolderDesc=Trình cài đặt sẽ tạo lối tắt ứng dụng tại đâu?
vi.SelectStartMenuFolderLabel3=Trình cài đặt sẽ tạo lối tắt trong thư mục Start Menu sau.
vi.SelectStartMenuFolderBrowseLabel=Nhấn Tiếp tục để tiến hành, hoặc nhấn Chọn... để đổi thư mục khác.
vi.NoProgramGroupCheck2=&Không tạo thư mục Start Menu
vi.WizardReady=Sẵn sàng cài đặt
vi.ReadyLabel1=Trình cài đặt đã sẵn sàng cài đặt [name] vào máy tính của bạn.
vi.ReadyLabel2a=Nhấn Cài đặt để bắt đầu, hoặc Quay lại nếu bạn muốn thay đổi thiết lập.
vi.ReadyLabel2b=Nhấn Cài đặt để bắt đầu cài đặt.
vi.ReadyMemoDir=Thư mục đích:
vi.ReadyMemoGroup=Thư mục Start Menu:
vi.ReadyMemoTasks=Tùy chọn bổ sung:
vi.WizardPreparing=Đang chuẩn bị cài đặt
vi.PreparingDesc=Trình cài đặt đang chuẩn bị cài đặt [name] lên máy tính của bạn.
vi.ApplicationsFound=Các ứng dụng sau đang sử dụng tệp cần cập nhật. Nên cho phép trình cài đặt tự động đóng các ứng dụng này.
vi.ApplicationsFound2=Các ứng dụng sau đang sử dụng tệp cần cập nhật. Nên cho phép trình cài đặt tự động đóng và khởi động lại sau khi cài đặt xong.
vi.CloseApplications=&Tự động đóng các ứng dụng
vi.DontCloseApplications=&Không đóng ứng dụng
vi.WizardInstalling=Đang cài đặt
vi.InstallingLabel=Vui lòng đợi trong khi trình cài đặt sao chép tệp [name] vào máy tính của bạn.
vi.FinishedHeadingLabel=Hoàn tất cài đặt [name]
vi.FinishedLabelNoIcons=Đã cài đặt xong [name] trên máy tính của bạn.
vi.FinishedLabel=Đã cài đặt xong [name] trên máy tính của bạn. Bạn có thể mở ứng dụng từ các lối tắt đã tạo.
vi.ClickFinish=Nhấn Hoàn tất để đóng trình cài đặt.
vi.StatusClosingApplications=Đang đóng ứng dụng đang chạy...
vi.StatusCreateDirs=Đang tạo thư mục...
vi.StatusExtractFiles=Đang giải nén tệp...
vi.StatusCreateIcons=Đang tạo lối tắt...
vi.StatusCreateRegistryEntries=Đang ghi cấu hình hệ thống...
vi.StatusSavingUninstall=Đang lưu thông tin gỡ cài đặt...
vi.StatusRunProgram=Đang hoàn tất cài đặt...
vi.StatusRestartingApplications=Đang khởi động lại ứng dụng...
vi.ConfirmUninstall=Bạn có chắc chắn muốn gỡ bỏ hoàn toàn %1 và mọi thành phần của ứng dụng không?
vi.UninstalledAll=Đã gỡ cài đặt hoàn toàn %1 khỏi máy tính của bạn.
vi.WizardUninstalling=Đang gỡ cài đặt
vi.StatusUninstalling=Đang gỡ cài đặt %1...

[CustomMessages]
vi.AdditionalIcons=Lối tắt & Khởi động:
vi.CreateDesktopIcon=Tạo biểu tượng trên &Desktop
vi.StartWithWindows=Khởi động cùng Windows (thu nhỏ xuống khay hệ thống)
vi.LaunchProgram=Mở %1 ngay sau khi hoàn tất
vi.UninstallProgram=Gỡ cài đặt %1

en.AdditionalIcons=Shortcuts & Startup:
en.CreateDesktopIcon=Create a &Desktop shortcut
en.StartWithWindows=Start with Windows (minimized to System Tray)
en.LaunchProgram=Launch %1
en.UninstallProgram=Uninstall %1

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"
Name: "startwithwindows"; Description: "{cm:StartWithWindows}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "{#SourceDir}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{group}\Mole Desktop"; Filename: "{app}\MoleDesktop.exe"; IconFilename: "{app}\MoleDesktop.exe"
Name: "{group}\{cm:UninstallProgram,Mole Desktop}"; Filename: "{uninstallexe}"
Name: "{userdesktop}\Mole Desktop"; Filename: "{app}\MoleDesktop.exe"; IconFilename: "{app}\MoleDesktop.exe"; Tasks: desktopicon

[Registry]
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "MoleDesktop"; ValueData: """{app}\MoleDesktop.exe"" --minimized"; Tasks: startwithwindows; Flags: uninsdeletevalue

[Run]
Filename: "{app}\MoleDesktop.exe"; Description: "{cm:LaunchProgram,Mole Desktop}"; Flags: nowait postinstall skipifsilent
Filename: "{app}\MoleDesktop.exe"; Flags: nowait; Check: ShouldRestartAfterSilentUpdate

[UninstallDelete]
Type: files; Name: "{app}\.installed"

[Code]
function ShouldRestartAfterSilentUpdate(): Boolean;
begin
  Result := WizardSilent and (Pos('/RESTARTAPPLICATIONS', Uppercase(GetCmdTail)) > 0);
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  MarkerPath: string;
  MarkerBody: AnsiString;
begin
  if CurStep = ssPostInstall then
  begin
    MarkerPath := ExpandConstant('{app}\.installed');
    MarkerBody := 'installed=1' + #13#10 + 'version={#AppVersion}' + #13#10;
    SaveStringToFile(MarkerPath, MarkerBody, False);
  end;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usPostUninstall then
  begin
    RegDeleteValue(HKCU, 'Software\Microsoft\Windows\CurrentVersion\Run', 'MoleDesktop');
  end;
end;
