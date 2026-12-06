<div align="center">

<img src="resources/icon.png" width="112" height="112" alt="SSH-Guard Logo" />

# SSH-Guard

**Go로 구축된 경량 제로 트러스트 SSH 네이티브 데스크톱 클라이언트**

순수 Go 네이티브 데스크톱 (MyGo + Ghostty · 100% 로컬 오프라인)

<p>
  <a href="README.md">简体中文</a> ·
  <a href="README.en.md">English</a> ·
  <a href="README.ja.md">日本語</a> ·
  <strong>한국어</strong>
</p>

<p>
  <a href="https://github.com/pandasir/ssh-guard/releases">
    <img src="https://img.shields.io/github/v/release/pandasir/ssh-guard?style=flat-square&color=2f81f7&label=Release" alt="Release" />
  </a>
  <a href="https://github.com/pandasir/ssh-guard/actions/workflows/build-release.yml">
    <img src="https://img.shields.io/github/actions/workflow/status/pandasir/ssh-guard/build-release.yml?style=flat-square&label=Build" alt="Build Status" />
  </a>
  <img src="https://img.shields.io/badge/Go-1.27+-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27+" />
  <img src="https://img.shields.io/badge/Desktop-MyGo%20%2B%20Ghostty-3fb950?style=flat-square" alt="MyGo + Ghostty" />
  <img src="https://img.shields.io/badge/Mode-100%25%20Offline-6e7681?style=flat-square" alt="100% Offline" />
  <a href="LICENSE">
    <img src="https://img.shields.io/github/license/pandasir/ssh-guard?style=flat-square&color=d29922" alt="MIT License" />
  </a>
</p>

<p>
  <a href="https://pandasir.github.io/ssh-guard/">공식 사이트</a> ·
  <a href="#핵심-기능">핵심 기능</a> ·
  <a href="#제로-트러스트-보안-아키텍처">보안 아키텍처</a> ·
  <a href="#빠른-시작">빠른 시작</a> ·
  <a href="#빌드-및-패키징">빌드 및 패키징</a> ·
  <a href="#환경-변수-및-튜닝">튜닝 및 보안</a>
</p>

</div>

---

## 개요

**SSH-Guard**는 개인 개발자와 운영 엔지니어를 위한 **제로 트러스트, 완전 오프라인** 네이티브 SSH 데스크톱 클라이언트입니다. **자격 증명 노출 최소화**를 핵심 원칙으로 삼아 마스터 비밀번호를 디스크에 기록하지 않고, 호스트 비밀 정보는 SSH 핸드셰이크 동안에만 메모리에서 복호화한 뒤 즉시 0으로 지웁니다. 호스트 지문 TOFU / MITM 검증, 위험 명령 실시간 차단, 표준 `asciinema v2` 세션 녹화 및 재생도 내장합니다.

순수 Go, [`MyGo`](https://github.com/egoist/mygo) 네이티브 데스크톱 프레임워크, Ghostty 터미널 엔진(`libghostty-vt`), 순수 Go SQLite로 구축되었습니다. 세션은 프로세스 내부에서 대상 서버에 직접 연결하며 로컬 네트워크 포트를 수신하지 않습니다. 네이티브 렌더링과 낮은 상주 메모리를 함께 제공합니다.

![SSH-Guard 작업 공간: 호스트 목록과 여러 로컬 터미널 탭](website/assets/workspace.png)

<p align="center"><sub>작업 공간 예시: SSH 호스트를 관리하고 여러 탭에서 로컬 터미널을 사용합니다. 스크린샷에는 데모 데이터를 사용했습니다.</sub></p>

## 핵심 기능

<table>
  <tr>
    <td width="50%" valign="top">
      <h3>🔐 제로 트러스트 봉투 암호화 보관소</h3>
      <p>마스터 비밀번호는 메모리에서 <strong>Argon2id</strong>(<code>t=3</code> / <code>64 MiB</code> / <code>p=4</code>)로 256-bit KEK를 파생하며 디스크에 기록되지 않습니다. 각 호스트 비밀번호, 개인 키, 개인 키 패스프레이즈는 독립적인 무작위 256-bit DEK와 <strong>AES-256-GCM</strong> 봉투 암호화로 SQLite에 저장됩니다. 핸드셰이크 완료 시, 30분 유휴 또는 최대 8시간 세션에 따른 자동 잠금 시, 수동 잠금 시, 종료 시 메모리를 즉시 0으로 지웁니다.</p>
    </td>
    <td width="50%" valign="top">
      <h3>⚡ 순수 Go 네이티브 데스크톱 + Ghostty 터미널</h3>
      <p><code>MyGo</code> + <code>libghostty-vt</code> 기반 네이티브 UI 및 터미널 렌더링. 프로세스 내 연결이므로 로컬 포트를 노출하지 않습니다. 여러 동시 SSH 세션 탭, 로컬 로그인 셸(호스트당 여러 개), 실시간 호스트 검색, 네이티브 개인 키 파일 선택기, 인라인 재연결, 순수 Go SQLite 기반 크로스 플랫폼 빌드를 지원합니다.</p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>🪶 철저한 저메모리와 유휴 시 회수</h3>
      <p>macOS는 GPU 렌더링이 기본 활성화됩니다. Windows는 드라이버 상주 메모리를 줄이기 위해 CPU 소프트웨어 렌더링(<code>MYGO_GPU=0</code>)이 기본이며, <code>MYGO_GPU=1</code>로 GPU 렌더링으로 되돌릴 수 있습니다. 기본 정적 커서, <code>libghostty-vt</code> 지연 로드, 탭당 256 KiB 스크롤백 상한, <code>GOGC=25</code>, 정상 상태 <code>GOMEMLIMIT=28 MiB</code>로 메모리 사용량을 억제합니다.</p>
    </td>
    <td width="50%" valign="top">
      <h3>🛡️ TOFU 고정과 MITM 차단</h3>
      <p>호스트에 처음 연결할 때 핸드셰이크를 일시 중지하고 서버의 <strong>SHA-256</strong> 공개 키 지문을 확인하는 대화 상자를 표시합니다(동시 연결 탭은 순서대로 확인을 기다립니다). 이후 연결에서 지문 변경이 감지되면 세션을 즉시 차단하고 <code>CRITICAL</code> 등급 <code>MITM_ALERT</code> 보안 감사 기록을 남깁니다.</p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>🚧 위험 명령 오작동 가드</h3>
      <p>터미널 입력 계층에서 일반적인 줄 편집 동작을 추적하고 셸 명령 구문(따옴표, 래퍼 명령, 여러 줄 붙여넣기, 히어도크 포함)을 분석합니다. 동시에 전체 화면 전환(vim/less 등)을 감시하여 편집기 내부에서의 잘못된 차단을 방지합니다. 치명적인 패턴과 일치하면 제출을 차단하고 <code>Ctrl+C</code>를 보내며, 빨간 배너를 출력하고 <code>BLOCKED_CMD</code> 감사 로그를 기록한 뒤 경고를 표시합니다.<br/><em>참고: 입력 계층 가드는 "오조작 방지" 보조 수단입니다. 원격 별칭, 스크립트, 기록 자동 완성은 인식할 수 없으며 서버 측 보안 경계가 아닙니다.</em></p>
    </td>
    <td width="50%" valign="top">
      <h3>🎬 표준 녹화와 스트리밍 재생</h3>
      <p>SSH 세션의 PTY 출력은 암호화된 <code>.cast.enc</code> 파일에 저장됩니다. 보관소를 잠금 해제하면 새 녹화와 기존 평문 <code>.cast</code>를 내장 플레이어에서 스트리밍으로 재생할 수 있습니다. <strong>1x / 2x / 4x</strong> 속도 전환, 일시 정지, 이어서 재생을 지원합니다. 다른 asciinema 플레이어를 사용하려면 녹화와 저장 위치를 선택하고 평문 <code>.cast</code> 내보내기를 확인하세요.</p>
    </td>
  </tr>
</table>

<details>
<summary><strong>클릭하여 펼치기: 내장 위험 명령 규칙 (호스트별로 개별 활성화 가능)</strong></summary>

| 규칙 분류 | 대표적인 차단 패턴 |
| :--- | :--- |
| **루트 또는 중요 경로의 재귀 삭제** | `rm -rf /`, `rm --recursive --force /`, `rm -rf ~/`, `$HOME`, `cd / && rm -rf *`, `/etc`, `/usr`, `/var/*` 등 (`sudo`, `env`, `bash -c` 같은 래퍼 지원) |
| **중요 경로 일괄 삭제 / 이동** | `find / -delete`, `mv /etc ...` 등 루트나 시스템 중요 경로에 대한 파괴적 작업 |
| **디스크 장치 포맷 또는 지우기** | `mkfs*`, `wipefs`, `blkdiscard`, `shred`, `mkswap`, `sgdisk -Z`, `parted mklabel` |
| **저수준 블록 장치 덮어쓰기** | `dd ... of=/dev/sd*`, `/dev/vd*`, `/dev/nvme*`, `/dev/mmcblk*` |
| **디스크 장치 직접 쓰기** | `> /dev/sda`, `tee /dev/nvme0n1` 등 원시 블록 장치 쓰기 |
| **Fork 폭탄** | `:(){ :\|:& };:` 및 동등한 재귀 파이프 폭탄 |
| **중요 경로 권한 / 소유자 재귀 변경** | `chmod -R 777 /`, `chown -R ... /etc` 등 |
| **종료 또는 재부팅 명령** | `shutdown`, `reboot`, `poweroff`, `halt`, `init 0/6`, `systemctl reboot/poweroff` |
| **방화벽 규칙 비우기** | `iptables -F` / `--flush`, `nft flush ruleset` |

</details>

## 제로 트러스트 보안 아키텍처

```mermaid
flowchart TB
    subgraph Vault["제로 트러스트 보관소 (internal/crypto)"]
        direction LR
        MP["마스터 비밀번호"] -->|"Argon2id (t=3, 64 MiB, p=4)"| KEK["메모리 내 KEK (디스크에 기록 안 함)"]
        KEK -.->|"AES-256-GCM 언랩"| DEK["임시 256-bit DEK"]
    end

    SQLite[("SQLite WAL (0600) · Hosts / KnownHosts / Audit")] -->|"암호화된 봉투"| DEK

    subgraph DesktopUI["네이티브 데스크톱 계층 (internal/desktopui)"]
        Desktop["MyGo 네이티브 UI + libghostty-vt (프로세스 내 네이티브 연결)"]
    end

    subgraph SSHCore["SSH 세션 코어 (internal/sshproxy)"]
        direction LR
        TOFU["TOFU / MITM 지문 검증"]
        Guard["CommandGuard 위험 명령 가드"]
        Rec["CastRecorder (asciinema v2)"]
    end

    DEK -->|"핸드셰이크 시 복호화 후 즉시 0으로 지움"| SSHCore
    Desktop <-->|"프로세스 내 메모리 채널"| SSHCore
    SSHCore -->|"SSH PTY (xterm-256color)"| Target["원격 SSH 서버"]
    Rec -->|"PTY 출력 암호화"| Cast[("로컬 .cast.enc 녹화")]
```

> [!IMPORTANT]
> **키 수명 주기 보장**: 복호화된 비밀번호, 개인 키, 패스프레이즈는 단일 SSH 핸드셰이크 호출 스택에만 존재합니다. 핸드셰이크 성공 여부와 관계없이 반환 전에 `Zeroize`가 바이트 단위로 덮어써 0으로 지웁니다. **30분** 초과 유휴, 잠금 해제 후 **8시간** 경과, 수동 잠금 또는 프로그램 종료 시 모든 세션과 메모리 내 KEK를 즉시 파괴하고 SQLite `PRAGMA shrink_memory`와 `debug.FreeOSMemory()`를 실행합니다.

## 빠른 시작

### 방법 1: 사전 빌드된 릴리스 다운로드 (권장)

[**GitHub Releases**](https://github.com/pandasir/ssh-guard/releases)에서 해당 플랫폼의 산출물을 다운로드하고 `SHA256SUMS.txt`를 확인하세요:

| 플랫폼 및 형태 | 릴리스 파일명 | 설명 |
| :--- | :--- | :--- |
| **macOS 13+ (Apple Silicon)** | `SSH-Guard-macOS-arm64.dmg` | 네이티브 데스크톱 설치 이미지 (서명된 `libghostty-vt.dylib` 내장) |
| **Windows 10/11 설치 프로그램 (x64)** | `SSH-Guard-Windows-amd64-installer.exe` | 시작 메뉴 바로 가기와 제거 프로그램이 포함된 NSIS 설치 마법사 (`ghostty-vt.dll` 내장) |
| **Windows 10/11 포터블 (x64)** | `SSH-Guard-Windows-amd64-portable.exe` | 100% 오프라인 설치 불필요 단일 파일. 첫 연결 시 `ghostty-vt.dll`을 검증하고 추출 |

#### 패키지 관리자 (macOS / Windows)

- **macOS (Homebrew Tap)**:

  ```bash
  brew install --cask pandasir/tap/ssh-guard
  ```

- **Windows (Scoop Bucket — 포터블 단일 파일)**:

  ```powershell
  scoop bucket add pandasir https://github.com/pandasir/scoop-bucket
  scoop install pandasir/ssh-guard
  ```

- **Windows (Winget — NSIS 설치 프로그램, `microsoft/winget-pkgs` 최초 병합 후 사용 가능)**:

  ```powershell
  winget install pandasir.SSH-Guard
  ```

> 유지관리자 설정: 공개 저장소 `pandasir/homebrew-tap`과 `pandasir/scoop-bucket`을 생성하고 `PACKAGE_MANAGER_TOKEN` 시크릿을 등록하세요. 로컬 생성 및 최초 `microsoft/winget-pkgs` 제출용 매니페스트는 `go run ./scripts/generate-package-manifests -version v<version> -checksums SHA256SUMS.txt -out-dir dist/package-manifests`로 생성할 수 있습니다. 최초 Winget PR이 병합되면 `WINGET_TOKEN`과 저장소 변수 `WINGET_ENABLED=true`를 설정하세요.

#### 설치 및 신뢰 안내

Linux 아카이브는 Ubuntu 24.04 LTS X11 세션에서 실행할 수 있습니다. `uname -m`이 `x86_64`이면 amd64, `aarch64`이면 arm64를 선택하세요. `libgtk-3-0t64`와 `fonts-noto-cjk`를 설치하고 같은 릴리스의 `SHA256SUMS.txt`로 확인하세요. 전용 디렉터리에 압축을 풀고 `./ssh-guard`를 실행합니다. 터미널 라이브러리가 포함되어 있습니다. 기본 데이터 경로는 `${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard`입니다. SSH 세션에서 포워딩 규칙을 직접 시작할 때 루프백 수신 포트가 열립니다.

1. **공식 Release에서 다운로드**: 같은 [GitHub Release](https://github.com/pandasir/ssh-guard/releases) 페이지에서 플랫폼에 맞는 패키지와 `SHA256SUMS.txt`를 다운로드합니다. macOS에서는 디스크 이미지를 열고 앱을 응용 프로그램 폴더로 드래그합니다. Windows에서는 설치 프로그램 또는 포터블 버전을 선택할 수 있습니다.
2. **다운로드 검증**: 다운로드 디렉터리에서 해당 명령을 실행하고 출력된 해시값을 `SHA256SUMS.txt`의 동일한 파일 이름에 적힌 값과 한 글자씩 비교합니다. Windows 예시는 포터블 버전이며, 설치 프로그램을 사용할 때는 파일 이름을 바꾸세요.

   ```bash
   # macOS
   shasum -a 256 SSH-Guard-macOS-arm64.dmg
   ```

   ```powershell
   # Windows PowerShell
   Get-FileHash .\SSH-Guard-Windows-amd64-portable.exe -Algorithm SHA256
   ```

   값이 다르면 파일을 실행하지 말고 공식 Release에서 다시 다운로드하세요. 체크섬은 파일이 목록과 일치하는지 확인합니다. 파일과 목록이 모두 교체된 경우 체크섬만으로 배포자의 신원을 증명할 수는 없습니다.
3. **macOS 첫 실행**: 현재 오픈 소스 빌드는 Apple의 공증을 받지 않아 Gatekeeper가 실행을 차단할 수 있습니다. 다운로드 출처와 체크섬을 확인한 후 시스템 설정의 「개인정보 보호 및 보안」에서 안내를 확인하고 열기를 선택할 수 있습니다. 그래도 열리지 않으면 다운로드하거나 클론한 저장소의 [`scripts/fix-mac-gatekeeper.sh`](scripts/fix-mac-gatekeeper.sh)를 확인한 뒤 실행할 수도 있습니다:

   ```bash
   ./scripts/fix-mac-gatekeeper.sh /Applications/SSH-Guard.app
   ```

   이 스크립트는 앱의 격리 속성을 제거하고 로컬에서 다시 서명한 뒤 서명 무결성을 확인합니다. 기본적으로 ad-hoc 서명을 사용하며, **Apple 공증을 받거나 배포자의 신원을 검증하지 않습니다**. 실행 전에 스크립트 내용을 읽어 보세요.

앱에는 사용 현황 텔레메트리가 없습니다. 업데이트 확인은 사용자가 수동으로 시작하며 HTTPS로 업데이트 정보를 가져옵니다. SSH 세션은 사용자가 지정한 서버에 연결합니다. SSH 녹화는 로컬에 저장되며 터미널 출력에 민감한 정보가 포함될 수 있으므로 안전하게 보관하세요.

### 방법 2: 소스에서 실행

#### 환경 요구 사항

- **Go 1.27+** (`mygo` CLI는 `go.mod`의 `tool` 지시문으로 고정되어 있으며 `go tool mygo`로 호출합니다)
- 지원 호스트 시스템:
  - **macOS**: macOS 13.0+ (Apple Silicon)
  - **Windows**: Windows 10 (1809+) / Windows 11 (x64)

#### 클론 후 개발 모드 시작

```bash
git clone https://github.com/pandasir/ssh-guard.git
cd ssh-guard

# MyGo 네이티브 데스크톱 개발 모드 시작
go run ./scripts/with-mygo-patch tool mygo dev
```

#### 로컬 터미널

보관소 잠금을 해제한 뒤 빈 작업 공간에서 **">_ 로컬 터미널 열기"** 또는 탭 바 오른쪽의 **"+ 터미널"**을 사용하면 같은 Ghostty 탭 패널에서 여러 개의 독립적인 로컬 로그인 셸을 열 수 있습니다(`#1 / #2 / ...`로 안정적으로 번호가 매겨지고, 상태 표시줄에 셸 제목이 표시되며, 종료 후 같은 자리에서 "터미널 다시 시작" 가능). 로컬 터미널은 `.cast` 녹화를 쓰지 않고 SSH 감사를 생성하지 않으며 TOFU와 위험 명령 가드에 참여하지 않습니다. 보관소를 잠그거나 앱을 종료하면 자동으로 닫힙니다.

#### SFTP 원격 파일

macOS(Apple Silicon) 또는 Windows(x64)에서 SFTP가 활성화된 SSH 호스트에 연결한 뒤 탭의 상태 표시줄에서 **远程文件**(원격 파일)을 선택합니다. 원격 디렉터리를 탐색하고, 현재 디렉터리에 로컬 파일 하나를 업로드하거나 선택한 일반 파일을 원하는 경로에 다운로드할 수 있습니다.

- 새 파일을 업로드하려면 서버가 OpenSSH의 `hardlink@openssh.com` v1을 지원해야 합니다. 기존 파일을 교체하려면 `posix-rename@openssh.com` v1이 필요합니다. 서버나 파일 시스템이 안전한 저장을 지원하지 않으면 오류가 표시됩니다.
- 기존 파일을 교체하려면 확인이 필요합니다. 새 파일은 접근이 제한된 상태로 생성되며 기존 소유자, 권한 또는 ACL이 달라질 수 있습니다. 검사 중 발견한 심볼릭 링크와 특수 파일은 거부합니다. SFTP v3에서는 검사 이후 원격 경로가 바뀌지 않는다고 보장할 수 없습니다.
- 취소하거나 연결이 끊기면 임시 파일이 남을 수 있습니다. 서버가 최종 저장을 확인하지 않으면 재연결한 뒤 메시지에 표시된 대상 경로를 확인하세요. 전송한 파일의 내용은 터미널 녹화에 포함되지 않습니다.


## 빌드 및 패키징

### macOS (Apple Silicon) 단일 명령 빌드

```bash
chmod +x scripts/*.sh

# 한 번에 완료: 경쟁 상태(race) 검사 포함 단위 테스트 → MyGo Vet → macOS .app / .dmg 빌드 및 서명 검증
./scripts/build-mac-m4.sh

# 네이티브 데스크톱 앱 시작
open dist/mygo/darwin-arm64/SSH-Guard.app
```

### macOS에서 Windows 데스크톱 크로스 컴파일 (NSIS 설치 프로그램 + 오프라인 포터블 단일 파일)

```bash
# macOS에서 NSIS 설치 프로그램을 만들려면 먼저 makensis 설치
brew install makensis

# NSIS 표준 설치 프로그램과 100% 오프라인 portable.exe를 동시에 생성
make build-desktop-win-nsis
```

빌드 산출물은 `dist/mygo/windows-amd64/`에 생성됩니다:
- `ssh-guard-setup-*-amd64.exe`: 설치 마법사, 시작 메뉴 바로 가기, 제거 프로그램이 포함된 NSIS 설치 프로그램 (`SSH-Guard.exe`와 `ghostty-vt.dll` 내장)
- `SSH-Guard-Windows-amd64-portable.exe`: 100% 오프라인 설치 불필요 단일 파일 데스크톱 앱

### Windows (PowerShell) 로컬 빌드

```powershell
# 한 번에 테스트, Windows NSIS 설치 프로그램, 오프라인 포터블 단일 파일 빌드 완료
.\scripts\build-windows.ps1

# 오프라인 포터블 빌드 시작
.\dist\mygo\windows-amd64\SSH-Guard-Windows-amd64-portable.exe
```

### Makefile 명령 빠른 참조

| 명령 | 설명 |
| :--- | :--- |
| `make test` | 경쟁 상태(race) 검사가 포함된 전체 단위 테스트 실행 |
| `make vet` | MyGo 네이티브 UI 정적 분석 실행 |
| `make dev-desktop` | MyGo 네이티브 데스크톱 핫 리로드 개발 모드 시작 |
| `make build-desktop-mac-m4` | macOS ARM64 네이티브 데스크톱 앱 빌드 및 엄격 검증 (`.app` + `.dmg`) |
| `make build-desktop-win-nsis` | Windows NSIS 설치 프로그램과 오프라인 포터블 단일 파일 빌드 |
| `make fix-mac-sign` | 로컬 빌드 `.app`의 macOS 격리 속성 제거 후 재서명 및 검증 |
| `make clean` | `bin/`, `dist/`, `.mygo/` 등 빌드 산출물과 캐시 정리 |

### GitHub Actions 자동 빌드 및 릴리스

저장소에는 [`.github/workflows/build-release.yml`](.github/workflows/build-release.yml)이 포함되어 있습니다. `v*` 태그를 푸시하면 Go 1.27 환경에서 macOS와 Windows 데스크톱 산출물을 병렬로 빌드하고, 서명된 온라인 업데이트 아카이브 / 델타 패치 / 매니페스트(`ssh-guard-*-<target>.tar.gz`, `*.delta`, `update-<target>.json`)를 생성하며, `SHA256SUMS.txt`를 집계하고 GitHub Release를 만듭니다:

```bash
git tag v0.7.0
git push origin v0.7.0
```

GitHub **Actions** 페이지에서 `workflow_dispatch`로 수동 빌드를 실행하고 Artifacts를 다운로드할 수도 있습니다.

#### 앱 내 업데이트 서명 키 설정 및 릴리스 체크리스트

SSH-Guard의 앱 내 업데이트는 기본적으로 **백그라운드 자동 네트워크 연결을 하지 않습니다**. "SSH-Guard 정보 -> 업데이트 확인" 또는 메뉴 바의 "업데이트 확인..."을 직접 클릭할 때만 시스템 프록시 / `HTTPS_PROXY`를 통해 GitHub Releases를 확인하며, 바이너리에 컴파일된 Ed25519 공개 키로 서명을 반드시 검증합니다(Windows 포터블 빌드는 업데이트 여부만 확인하고 GitHub Releases 다운로드 페이지를 엽니다).

1. **Ed25519 서명 키 쌍을 한 번만 생성 (개인 키를 절대 Git에 커밋하지 마세요)**:
   ```bash
   go tool mygo keygen
   ```
   - 생성된 공개 키 `mygo-update.pub`의 내용을 `mygo.json`의 `updates.publicKey` 필드에 넣습니다.
   - 생성된 개인 키 `mygo-update.key`의 내용을 GitHub 저장소 Secret `MYGO_UPDATER_PRIVATE_KEY`에 저장합니다(오프라인 비밀번호 관리자에도 백업하세요. 개인 키를 잃으면 이전 버전이 온라인으로 업데이트할 수 없습니다).
2. **매 릴리스 전 버전 동기화 체크리스트**:
   - `mygo.json`의 `"version"` 필드 업데이트;
   - `internal/desktopui/about_modal.go`의 `appFallbackVersion` 업데이트;
   - 저장소 루트의 `CHANGELOG.md`에 해당 `## <version>` 섹션 추가(`go tool mygo build`가 자동으로 추출하여 `update-<target>.json`에 기록);
   - 해당 `v<version>` 태그를 푸시하여 릴리스 트리거.

## 환경 변수 및 튜닝

### 환경 변수 목록

| 변수명 | 적용 범위 | 기본 동작 및 설명 |
| :--- | :--- | :--- |
| `SSH_GUARD_DATA_DIR` | 모든 플랫폼 | 데이터베이스 및 녹화 디렉터리 사용자 지정 (기본 설정 디렉터리 덮어쓰기) |
| `MYGO_GPU` | Windows | 설정하지 않으면 기본적으로 `MYGO_GPU=0`(CPU 소프트웨어 렌더링, 저메모리) 활성화. `1`로 설정하면 GPU 하드웨어 렌더링으로 복귀 |
| `MYGO_GHOSTTY_VT` | 모든 플랫폼 / 포터블 | 사용자 지정 `libghostty-vt` / `ghostty-vt.dll` 동적 라이브러리 경로를 수동 지정 |
| `GOGC` | 모든 플랫폼 | 기본값 `25`. 명시적으로 설정한 값이 우선 적용됨 |
| `GOMEMLIMIT` | 모든 플랫폼 | 정상 상태 기본값 `28 MiB` (Argon2id 잠금 해제 순간에만 `96 MiB`로 일시 상향한 뒤 즉시 OS에 반환) |

> [!NOTE]
> **Windows에서 GPU 렌더링으로 복귀하는 예 (PowerShell)**: 고해상도 화면에서 GPU 하드웨어 렌더링을 선호한다면 환경 변수로 명시적으로 활성화할 수 있습니다:
> ```powershell
> $env:MYGO_GPU = "1"
> .\SSH-Guard.exe
> ```

### 데이터 저장 경로

- **기본 데이터 디렉터리**:
  - macOS: `~/Library/Application Support/SSH-Guard`
  - Windows: `%AppData%\SSH-Guard`
  - 사이드바 하단의 **"데이터 디렉터리"**를 클릭하면 바로 열 수 있습니다. 새 녹화는 `.cast.enc` 형식이며 업그레이드 후에도 기존 평문 `.cast`를 재생할 수 있습니다. 내보낸 평문 파일은 현재 사용자만 접근할 수 있는 권한으로 생성됩니다.
- **Windows 포터블 런타임 캐시**: `SSH-Guard-Windows-amd64-portable.exe`는 첫 SSH 연결, 로컬 터미널 실행 또는 녹화 재생 시에만 내장 `ghostty-vt.dll`을 스트리밍 SHA-256으로 검증하고 `%LocalAppData%\SSH-Guard\natives\ghostty-vt-<sha256 앞 12자>.dll`에 원자적으로 추출합니다. 잠금 화면과 호스트 관리 화면에서는 런타임 라이브러리 오버헤드가 전혀 없습니다.

## 프로젝트 구조

```text
ssh-guard/
├── main.go                          # MyGo 네이티브 데스크톱 진입점 및 저메모리 런타임 설정
├── mygo.json                        # MyGo 크로스 플랫폼 앱 메타데이터 및 패키징 설정 (macOS 13+ / Windows NSIS)
├── Makefile                         # 테스트, 정적 분석, 데스크톱 빌드 단축 명령
├── resources/icon.png               # 크로스 플랫폼 앱 아이콘
├── internal/
│   ├── crypto/                      # Argon2id KEK + AES-256-GCM 봉투 암호화 보관소 및 메모리 제로화
│   ├── store/                       # 순수 Go SQLite (WAL) 영속화 계층 (호스트, 지문, 감사, 녹화)
│   ├── sshproxy/                    # SSH 세션 코어 (DialSession/LiveSession), TOFU/MITM, 명령 가드, 스트리밍 .cast 입출력
│   └── desktopui/                   # MyGo 네이티브 데스크톱 UI (잠금 해제, 멀티 탭 Ghostty, TOFU 큐, 감사/재생, 포터블 DLL 추출)
├── scripts/                         # macOS / Windows 단일 명령 빌드 및 Gatekeeper 서명 복구 스크립트
└── .github/workflows/               # GitHub Actions 멀티 플랫폼 데스크톱 빌드 및 릴리스 파이프라인
```

## 라이선스

이 프로젝트는 [MIT License](LICENSE)로 오픈 소스로 공개되어 있습니다. Issue와 Pull Request를 환영합니다.
