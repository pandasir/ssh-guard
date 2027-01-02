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
- **Ubuntu (DEB)** 릴리스에 `.deb`가 있으면 `dpkg --print-architecture`로 아키텍처를 확인하고 해당 파일을 다운로드한 뒤 검증하세요. 다운로드 폴더에서 `sudo apt install ./ssh-guard_2.1.0_amd64.deb`의 파일명을 실제 파일명으로 바꿔 실행하세요.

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

### 터미널 AI 도우미

AI는 기본적으로 꺼져 있습니다. 보관함을 잠금 해제한 뒤 **Terminal → AI Settings**에서 서비스 주소를 입력하고 인증이 필요하면 API 키도 입력합니다. **Fetch Models**를 눌러 목록에서 모델을 검색해 선택하거나 모델 이름을 직접 입력합니다. **Test Connection**으로 연결을 확인한 뒤 **Save**를 눌러 저장합니다.

- **Local only**는 루프백 주소에 직접 연결합니다. Ollama는 `http://127.0.0.1:11434/v1`과 설치된 모델 이름을 입력합니다. 인증이 필요 없으면 키를 비워 둡니다.
- **Allow**는 OpenAI Chat Completions 호환 서비스의 HTTPS 기본 주소(예 `https://api.openai.com/v1`)를 사용합니다. 호스트, 상위 그룹 및 점프 호스트 중 가장 엄격한 제한이 적용됩니다.

`⌘I`(Windows/Linux는 `Ctrl+Alt+I`)로 명령을 생성합니다. 터미널에서 텍스트를 선택하고 오른쪽 클릭 메뉴 또는 명령 팔레트에서 명령 설명, 오류 분석, 영향 검토를 선택합니다. 전송 대상과 민감 정보가 가려진 내용을 확인한 후 보내세요. OSC 133을 지원하는 SSH 프롬프트가 대기 중이면 제안을 초안에 삽입하고 Enter를 눌러 명령 가드 검사를 거친 후 실행할 수 있습니다. 다른 터미널에서는 제안을 복사할 수 있습니다.

**Terminal → AI Chat**에서 사이드바를 엽니다. 창마다 최근 질문과 답변을 최대 8개, 총 256 KiB까지 메모리에 보관합니다. **Include Turn**과 **Add Context**로 이번 요청에 포함할 대화, 출력, 작업 디렉터리, 명령 결과 또는 기록을 선택하고 민감 정보가 가려진 내용을 확인한 후 보냅니다.

**Complete Command with AI**에서 입력한 명령의 나머지 부분을 제안받을 수 있습니다. 연결 실패 또는 경로 진단 후에는 원인 분석을 요청할 수 있습니다. SFTP 편집기에서 텍스트를 선택하고 **AI Review**로 변경 사항을 개별 적용한 뒤 직접 저장합니다. 녹화 목록의 **Summary**에서 구간을 초 단위로 지정하고 요약을 Markdown으로 내보낼 수 있습니다.

설정, 키, 접근 제한은 로컬에서 암호화해 저장합니다. 오프라인 백업을 복원한 후에는 다시 설정하세요.

### 단일 호스트 AI 진단

저장된 Linux 호스트에 연결하고 **Terminal → AI Diagnosis** 또는 왼쪽의 별 모양 아이콘을 선택합니다. 진단에는 스트리밍 도구 호출을 지원하는 Chat Completions 모델이 필요합니다. 텍스트 전용 모델은 **Ask**로 전환해 사용하세요.

1. 확인할 문제를 입력하고 **Review checks**를 선택합니다. **Resources to inspect**에서 systemd 서비스 이름, Docker 컨테이너 이름 또는 절대 경로를 확인하고 불필요한 항목을 해제합니다. 각 항목을 펼쳐 실제 작업을 보고 **Limits**에서 시간이나 횟수를 줄일 수 있습니다.
2. 호스트, 모델, 전송 대상과 민감 정보가 가려진 첫 요청을 확인합니다. 기본 설정에서는 이후 요청마다 **Send**를 누릅니다. 자동 전송을 쓰려면 **Approve and send**를 누르기 전에 **Auto-send selected metrics**를 켜고 항목별로 공유 범위를 선택합니다. 자동 전송 범위는 민감 정보가 가려진 목표, 점검 ID, 상태, 승인한 수치로 제한됩니다. 로그, 구성 파일, 터미널 출력 원문은 따로 검토합니다.
3. 현재 연결의 독립 채널에서 읽기 전용으로 점검합니다. 패널을 접어도 작업이 계속되며 명령 가드가 승인을 요청하면 대기합니다. 언제든지 작업을 일시 정지하거나 자동 전송을 취소하거나 작업을 중지할 수 있습니다.

- **명령 실패**　셸이 OSC 133으로 0이 아닌 종료 코드를 반환하면 명령 옆의 아이콘을 누르거나 명령 팔레트에서 **Diagnose failed command**를 선택합니다. 종료 코드, 소요 시간, 출력을 확인할 수 있습니다. 기록이 꺼져 있거나 출력 범위를 확인할 수 없다면 텍스트를 선택한 뒤 **Add Context → Terminal Selection**으로 추가합니다.
- **리소스 사용량 증가**　**Resource Monitor**에서 CPU 또는 메모리 사용률이 연속 두 번 90% 이상이면 해당 지표 옆에 아이콘이 나타납니다. 이 아이콘을 누르거나 명령 팔레트에서 **Diagnose high CPU usage** 또는 **Diagnose high memory usage**를 선택하면 두 측정 시각과 수치가 초안에 들어갑니다. 승인 전에는 로컬에서만 처리합니다.
- **디스크 공간**　**Directory**에 `/var`를 입력하면 해당 마운트의 용량과 inode를 함께 확인합니다. 같은 파일시스템 안에서 최대 3단계, 512개 항목의 논리적 파일 크기를 집계합니다. 결과를 펼치면 누락 범위를 볼 수 있습니다.
- **간헐적인 Nginx 502 오류**　**Service**에 `api-b.service`를 입력하고 접근 로그와 upstream 설정 파일을 지정합니다. 최근 10분 동안 오류에 `service=api-b upstream=127.0.0.1:8002`가 기록되고 설정의 `server` 행에 `# service=api-b`가 있으면 같은 인스턴스로 연결할 수 있습니다. 로그 구간, 서비스 시작 시각, 주 프로세스의 수신 포트를 대조해 실제 포트가 `8102`라면 의도한 포트를 확인합니다.

진단 한 건당 최대 5분 동안 점검 8회, 모델 요청 10회까지 가능합니다. 로그는 마지막 32 KiB, 설정 파일은 최대 32 KiB까지 읽습니다. **Add Context → Command Output**에서 최근 명령을 선택하거나 최근 줄 수를 지정할 수 있습니다. 종료 후 **Follow up**에서 다시 사용할 근거를 선택하고 새 작업을 승인합니다.

### 단일 호스트 복구

위 502 진단 결과에서 **Agent**를 선택합니다. **Expected port 8102**를 누르면 `api-b`의 upstream 포트를 `8002`에서 `8102`로 바꾸는 차이를 미리 볼 수 있습니다. `8002`를 선택하면 애플리케이션의 수신 설정을 확인합니다. SFTP 편집기에서도 선택한 부분을 **Agent revision**으로 수정해 변경 사항을 개별 검토하거나 직접 편집한 초안을 **Review in Agent**로 넘길 수 있습니다.

1. 대상 파일과 소유자가 같고 서비스 설정을 읽는 경로 밖에 있는 기존 원격 디렉터리(`0700`)를 백업 위치로 지정합니다. 프록시 서비스와 실행 중인 Nginx의 기본 설정 파일을 확인하고 **Preview plan**에서 전체 차이와 명령을 검토합니다. 백업 및 저장, `nginx -t`, 다시 불러오기, 검증을 순서대로 선택하고 **Approve selected**를 누릅니다. 실패하면 중단하며 재시작은 별도로 승인해야 합니다.
2. **Verify traffic**에서 접근 로그, 경로(예 `/api/orders`), 인스턴스와 포트를 지정합니다. 기본 기준은 60초 이내에 대상에 도달한 실제 요청이 3건 이상이고 모두 2xx를 반환하는 것입니다. 표본이 부족하면 **Unverified**로 표시됩니다. 직접 변경한 뒤에는 **Verify current state**로 검증할 수 있습니다.
3. **Unknown outcome**이 표시되면 다시 연결해 **History → Inspect**에서 확인합니다. 서비스가 실행 중이라는 사실만으로는 다시 불러오기의 성공 여부를 확인할 수 없습니다. 롤백은 역방향 차이를 검토해 별도로 승인합니다. 복원 전에 현재 버전도 백업합니다. 원격 백업(`0600`)은 **Delete backup**을 별도로 승인할 때까지 보관됩니다.

첫 버전은 1 MiB 이하의 UTF-8 텍스트 파일 한 개와 기본 설정 파일을 확인할 수 있는 Nginx 작업을 지원합니다. 설치, 업그레이드, 그 밖의 배포와 일반적인 정리 작업은 직접 수행하세요.

### 호스트 메모리와 운영 절차

호스트 메모리는 기본적으로 꺼져 있습니다. AI를 켜고 호스트 키를 확인한 후 저장한 호스트를 마우스 오른쪽 버튼으로 클릭하고 **Host memory → Enable host memory**를 선택합니다.

1. 502 작업이 끝나면 사이드바에서 **Memory and runbooks → Remember…**를 엽니다. 프로젝트 이름을 입력하고 증상, 가설, 검증 결과를 확인한 뒤 보관할 항목을 골라 **Save selected**를 누릅니다. 디렉터리는 별도로 선택합니다. **Host memory → Tasks**에서 점검 단계가 있는 기록을 열고 **Save as runbook**을 누르면 순서와 실행 및 중지 조건을 편집할 수 있습니다.
2. 같은 호스트에 다시 연결해 “502 오류가 다시 발생했어요”라고 입력하면 앱이 이 기기에서 기록을 검색합니다. 매번 프로젝트와 날짜를 확인해 필요한 항목만 선택하고 민감 정보가 가려진 전송 내용을 검토합니다. 원래 정보 출처와 현재 연결에 적용되는 모델 접근 정책 중 가장 엄격한 제한을 따릅니다.
3. 작업을 닫고 AI 사이드바에서 **Memory and runbooks → Host memory… → Runbooks**를 엽니다. 절차를 선택해 **Diagnose** 또는 **Agent**를 누르고 현재 서비스 이름과 로그 및 설정 파일 경로를 입력합니다. 기본 설정에서는 **Approve checks**를 누른 후 매번 전송 내용을 확인하고 **Send**를 누릅니다. 포트가 일치하면 이전 가설은 배제됩니다. **Agent** 모드에서 여전히 차이가 있으면 점검 후 **Agent**를 다시 눌러 의도한 포트를 확인하고 변경을 별도로 승인합니다.

**Host memory**에서 기록을 열고 **Delete**를 누르면 해당 항목이 삭제되고 **Clear memory**를 누르면 전체 기록이 삭제됩니다. **Enable host memory**를 꺼도 이 기기에 암호화된 기록은 조회하거나 삭제할 수 있습니다. 호스트를 삭제하거나 주소, 포트, 사용자 이름을 변경하거나 신뢰한 호스트 키를 제거 또는 교체하면 해당 호스트의 메모리가 자동으로 지워집니다. 오프라인 백업을 복원한 후에도 메모리는 비어 있습니다.

### 시간 지정 모니터링

기본 설정은 30초 간격으로 10분간 측정하며 최대 30분까지 관찰할 수 있습니다. 실행 버전은 systemd의 `StatusText=version=1.2.3`에서 읽습니다. 업스트림 포트를 비교하려면 `server` 줄에 `# service=api-b`를 표시합니다. 접근 로그에는 시각, 상태 코드, 경로, 서비스가 필요합니다(예 `2027-01-02T10:00:00Z status=502 route=/api/orders upstream=127.0.0.1:8002 service=api-b`).

1. **AI Diagnosis**에서 **Observe**를 선택합니다. **History**에서 다시 불러오기나 재시작에 성공한 항목 옆의 **Observe**를 누르면 확인된 배포 시각을 사용할 수 있습니다. **Memory and runbooks → Host memory… → Runbooks**에서 절차를 열고 **Observe**를 선택해도 됩니다.
2. **Service and version**과 **HTTP error rate**를 선택하고 서비스(예 `api-b`), 접근 로그, 업무 경로(예 `/api/orders`)를 입력합니다. 포트는 선택 사항입니다. 설정을 비교하려면 **Nginx upstream port**를 선택하고 설정 파일 경로를 입력합니다. **Wait for release** 또는 **Start now**를 선택한 뒤 **Review plan**에서 간격, 한도, 알림 조건을 검토하고 **Approve observation**을 누릅니다. 배포를 기다리는 경우 실제 배포 시점에 **Mark release**를 눌러 배포 전후 측정값을 구분합니다.
3. 기본 설정에서는 종료 시 HTTP 로그를 한 번 더 읽고 이상이 있을 때만 알립니다. **Hide**로 접은 뒤 사이드바의 **Observations**에서 다시 엽니다. **Stop observation**으로 중지한 뒤 **Summary and export**에서 요약을 확인할 수 있습니다. **Close task**는 작업 데이터를 지웁니다. 유효한 요청이 없으면 오류율은 미검증으로 표시됩니다.

모델에 분석을 요청하려면 **Interpret**에서 민감 정보가 가려진 내용을 확인한 뒤 **Send**를 누릅니다. 단일 호스트 모니터링 중에는 **Auto-interpret new incidents**에서 전송 항목과 횟수를 제한할 수 있습니다. 여러 호스트의 분석은 요청마다 승인해야 합니다.

### 여러 호스트 AI 진단

AI를 켜고 저장한 호스트나 일괄 실행 결과를 선택한 뒤 **AI Diagnostics**를 엽니다. 마운트 지점별로 디스크와 inode 사용률을 비교하고 커널 버전별로 그룹화할 수 있습니다. 측정값을 선택하면 원본 출력 행을 확인할 수 있습니다.

질문을 입력하고 **Create Plan**에서 호스트 별칭과 가려진 내용을 검토한 뒤 전송합니다. 대상과 점프 호스트 중 가장 엄격한 제한이 적용됩니다. 명령과 조건을 검토하고 실행할 항목을 개별 승인합니다. 미리보기는 1분 후 만료되며 계획 변경과 재시도에는 새 승인이 필요합니다. **Analyze Results**에서 변경, 검증 및 롤백 제안을 확인하고 **Report**에서 Markdown을 내보낼 수 있습니다. 작업을 닫거나 보관함을 잠그면 작업 내용이 지워집니다.

여러 호스트를 선택한 뒤 **AI Diagnostics → Compare over time**에서 같은 시간대와 서비스, 로그 범위를 확인하고 승인합니다. C에서만 502가 발생했다면 지표별로 C와 비교할 호스트 A 또는 B를 선택합니다. 근거를 열어 최초 이상 구간, 요청 수, 서비스 버전과 upstream 포트를 비교합니다. 요청이 없는 호스트는 미검증 상태로 남습니다. **Investigate**에서 단일 호스트의 점검 범위와 권한을 새로 확인합니다.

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
