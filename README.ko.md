<div align="center">

<img src="resources/icon.png" width="112" height="112" alt="SSH-Guard Logo" />

# SSH-Guard

**오픈소스 SSH 데스크톱 클라이언트. 위험한 명령을 Enter 전에 막습니다**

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
  <a href="LICENSE">
    <img src="https://img.shields.io/github/license/pandasir/ssh-guard?style=flat-square&color=d29922" alt="MIT License" />
  </a>
</p>

<p>
  <a href="https://pandasir.github.io/ssh-guard/">공식 웹사이트</a> ·
  <a href="#주요-기능">주요 기능</a> ·
  <a href="#설치-및-사용">설치 및 사용</a> ·
  <a href="#소스에서-빌드">소스에서 빌드</a> ·
  <a href="#설정-및-데이터-디렉터리">설정 및 데이터 디렉터리</a>
</p>

</div>

---

**SSH-Guard**는 보안과 로컬 프라이버시를 중시하는 크로스 플랫폼 네이티브 SSH 데스크톱 클라이언트입니다. 모든 호스트 설정, 자격 증명 및 세션 녹화는 로컬에 암호화되어 저장되며, 클라우드 서비스에 의존하지 않고 기본적으로 네트워크 포트를 열지 않습니다.

![SSH-Guard 작업 공간](website/assets/workspace.png)

---

## 주요 기능

- **로컬 암호화 볼트**: 마스터 비밀번호로 잠금 해제하며 자동 잠금, 수동 잠금, 오프라인 암호화 백업 및 복원을 지원합니다.
- **호스트 및 인증 관리**: 그룹, 태그, 실시간 검색으로 관리하고 `~/.ssh/config`에서 가져올 수 있습니다. 비밀번호, 개인 키, 공유 키 볼트, OpenSSH 사용자 인증서, 로컬 SSH Agent, Keyboard-Interactive 인증을 지원합니다.
- **멀티 탭 및 분할 터미널**: 멀티 탭과 최대 4개 창 가로/세로 분할, 스크롤백 검색, 오프라인 명령어 스니펫, 멀티 탭 로컬 셸을 지원합니다.
- **연결 및 명령 보호**: 첫 연결 시 호스트 지문 확인 및 변경 시 자동 차단, 위험 명령어 오작동 방지 가드(사용자 지정 규칙 및 호스트별 예외 지원), 내보내기 가능한 보안 감사 로그를 제공합니다.
- **세션 녹화 및 재생**: SSH 세션을 로컬에 암호화하여 녹화하고 앱 내 배속 재생(`1x` / `2x` / `4x`) 및 표준 `.cast` 내보내기를 지원합니다.
- **점프 호스트, 프록시 및 포트 포워딩**: 다중 홉 연결, 대화형 배스천/게이트웨이 명령, HTTP/SOCKS5 첫 홉 프록시, 로컬(`-L`), 원격(`-R`), 동적(`-D`) 포트 포워딩을 지원합니다.
- **SFTP 원격 파일**: 터미널 옆 파일 서랍에서 디렉터리 탐색, 드래그 앤 드롭 업로드, 일괄 전송, 텍스트 인라인 편집, 생성/이름 변경/삭제 및 권한 수정이 가능합니다.

---

## 설치 및 사용

### 다운로드

[GitHub Releases](https://github.com/pandasir/ssh-guard/releases)에서 플랫폼에 맞는 패키지를 다운로드하고 `SHA256SUMS.txt`로 검증하세요:

| 플랫폼 | 파일명 | 설명 |
| :--- | :--- | :--- |
| **macOS 13+ (Apple Silicon)** | `SSH-Guard-macOS-arm64.dmg` | 네이티브 데스크톱 설치 이미지 |
| **macOS 13+ (Intel)** | `SSH-Guard-macOS-amd64.dmg` | 네이티브 데스크톱 설치 이미지 |
| **Windows 10/11 (x64)** | `SSH-Guard-Windows-amd64-installer.exe` | 설치 프로그램 버전 |
| **Windows 10/11 포터블 (x64)** | `SSH-Guard-Windows-amd64-portable.exe` | 무설치 단일 파일 버전 |
| **Ubuntu 24.04 LTS (X11, amd64 / arm64)** | `ssh-guard_<version>_<arch>.deb` | APT가 필요한 의존성을 함께 설치합니다 |
| **Linux (amd64 / arm64)** | `ssh-guard-<version>-linux-<arch>.tar.gz` | Ubuntu 24.04 LTS (X11)용 |

### 패키지 관리자

- **macOS (Apple Silicon · Homebrew)**:
  ```bash
  brew install --cask pandasir/tap/ssh-guard
  ```
- **Windows (Scoop, 포터블)**:
  ```powershell
  scoop bucket add pandasir https://github.com/pandasir/scoop-bucket
  scoop install pandasir/ssh-guard
  ```
- **Ubuntu (DEB)** 릴리스에 `.deb`가 있으면 `dpkg --print-architecture`로 아키텍처를 확인하고 해당 파일을 다운로드한 뒤 검증하세요. 다운로드 폴더에서 `sudo apt install ./ssh-guard_1.7.2_amd64.deb`의 파일명을 실제 파일명으로 바꿔 실행하세요.

### 첫 실행 안내

- **macOS**: 오픈소스 빌드는 Apple 공증을 받지 않았습니다. **시스템 설정 → 개인정보 보호 및 보안**에서 실행을 허용하거나, 저장소 디렉터리에서 `./scripts/fix-mac-gatekeeper.sh /Applications/SSH-Guard.app`을 실행하여 로컬 서명을 적용하세요.
- **Linux 압축 파일**: 실행 전 GTK 3 및 CJK 글꼴을 설치하세요(Ubuntu 24.04 기준):
  ```bash
  sudo apt install libgtk-3-0t64 fonts-noto-cjk
  ```

---

## 소스에서 빌드

**Go 1.27+** 및 **Git**이 필요합니다:

```bash
git clone https://github.com/pandasir/ssh-guard.git
cd ssh-guard

# 개발 모드 실행
make dev-desktop
```

자주 사용하는 명령어:

| 명령어 | 설명 |
| :--- | :--- |
| `make test` | 단위 테스트 실행 |
| `make vet` | 정적 검사 실행 |
| `make build-desktop-mac` | 현재 Mac의 아키텍처에 맞게 앱 및 `.dmg` 빌드 |
| `make build-desktop-mac-intel` | Intel Mac용 빌드(amd64) |
| `make build-desktop-mac-m4` | Apple Silicon용 빌드(arm64) |
| `make build-desktop-win-nsis` | Windows 설치 프로그램 및 포터블 exe 빌드 (크로스 컴파일 시 `makensis` 필요) |
| `make build-desktop-linux` | Linux amd64 / arm64 DEB 패키지 및 아카이브 빌드 |

---

## 설정 및 데이터 디렉터리

### 기본 데이터 디렉터리

- **macOS**: `~/Library/Application Support/SSH-Guard`
- **Windows**: `%AppData%\SSH-Guard`
- **Linux**: `${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard`

사이드바 하단의 **더 보기(More)** 메뉴에서 **데이터 디렉터리(Data Directory)**를 선택해 엽니다. 다음 환경 변수로 경로를 지정할 수도 있습니다.

| 환경 변수 | 설명 |
| :--- | :--- |
| `SSH_GUARD_DATA_DIR` | 데이터베이스 및 녹화 파일 저장 경로 지정 |
| `MYGO_GPU` | Windows에서 `1`로 설정 시 GPU 하드웨어 렌더링 활성화 |

---

## License

[MIT License](LICENSE)로 배포됩니다. Issue 및 Pull Request를 환영합니다.
