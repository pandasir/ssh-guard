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

**SSH-Guard**는 크로스 플랫폼 네이티브 SSH 데스크톱 클라이언트입니다. 호스트 설정은 기기에 저장하고 인증 정보, 명령 스니펫, 세션 녹화는 로컬에서 암호화합니다. 클라우드 서비스 없이 사용할 수 있으며 포트 포워딩은 기본적으로 꺼져 있습니다.

![SSH-Guard 작업 공간](website/assets/workspace.png)

---

## 주요 기능

- **로컬 볼트**　마스터 비밀번호로 잠금을 해제하며 수동 잠금과 미사용 시 자동 잠금을 지원합니다. 암호화된 파일로 오프라인 백업 및 복원이 가능합니다.
- **호스트 관리**　계층형 그룹과 태그로 호스트를 검색할 수 있습니다. 호스트나 그룹 전체를 끌어서 옮기거나 여러 호스트를 선택해 그룹을 변경하고 태그를 추가하거나 삭제할 수 있습니다.
- **설정 가져오기**　`~/.ssh/config`를 가져올 수 있습니다. Xshell, FinalShell, SecureCRT, PuTTY, MobaXterm, Tabby, WindTerm에서는 호스트 이름, 주소, 포트, 사용자 이름과 그룹을 가져옵니다. 인증 정보는 별도로 설정하세요.
- **SSH 인증**　비밀번호, 개인 키, 공유 키 저장소, OpenSSH 사용자 인증서, 로컬 SSH 에이전트, 키보드 대화형 인증을 지원합니다.
- **터미널과 작업 공간**　로컬 셸과 SSH 세션을 탭으로 열고 이전 출력을 검색할 수 있습니다. SSH 탭은 최대 4개 창으로 분할할 수 있습니다. 원격 호스트에 `tmux`가 설치되어 있으면 세션을 만들거나 분리하고 작업 공간을 복원할 때 다시 연결할 수 있습니다.
- **일괄 실행**　`{{service}}` 같은 매개변수를 포함한 여러 줄의 스크립트를 저장할 수 있습니다. 호스트 또는 그룹을 선택하고 값이 적용된 명령을 미리 본 뒤 호스트별로 실행 결과를 확인하세요.
- **연결 및 명령 보호**　처음 연결할 때 호스트 지문을 확인하고 지문이 바뀌면 연결을 차단합니다. 위험한 명령을 검사할 규칙과 호스트별 예외를 설정하고 감사 로그를 내보낼 수 있습니다.
- **세션 녹화 및 재생**　SSH 세션을 1배속, 2배속, 4배속으로 재생하거나 표준 `.cast` 형식으로 내보낼 수 있습니다.
- **점프 호스트와 터널**　다중 홉, 대화형 배스천, 게이트웨이 명령, 첫 홉 HTTP/SOCKS5 프록시를 지원합니다. 로컬(`-L`), 원격(`-R`), 동적(`-D`) 터널은 탭을 닫아도 백그라운드에서 실행할 수 있습니다. 잠금 해제 시 자동으로 시작할 터널을 선택할 수 있으며 볼트를 잠그면 모두 중지됩니다.
- **SFTP 파일 관리**　두 창에서 같은 이름의 폴더를 함께 탐색하고 파일과 폴더를 양방향으로 끌어 놓거나 서버 간에 복사할 수 있습니다. 이동, 이름 변경, 재귀 삭제, 압축과 압축 해제, 권한 변경을 지원합니다. 텍스트를 편집해도 읽기·쓰기·실행 권한이 유지됩니다.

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

- **macOS (Homebrew)**:
  ```bash
  brew install --cask pandasir/tap/ssh-guard
  ```
- **Windows (Scoop, 포터블)**:
  ```powershell
  scoop bucket add pandasir https://github.com/pandasir/scoop-bucket
  scoop install pandasir/ssh-guard
  ```
- **Ubuntu (DEB)** 릴리스에 `.deb`가 있으면 `dpkg --print-architecture`로 아키텍처를 확인하고 해당 파일을 다운로드한 뒤 검증하세요. 다운로드 폴더에서 `sudo apt install ./ssh-guard_1.8.0_amd64.deb`의 파일명을 실제 파일명으로 바꿔 실행하세요.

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
