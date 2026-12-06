<div align="center">

<img src="resources/icon.png" width="112" height="112" alt="SSH-Guard Logo" />

# SSH-Guard

**Go で構築された軽量ゼロトラスト SSH ネイティブデスクトップクライアント**

純 Go ネイティブデスクトップ（MyGo + Ghostty · 100% ローカル・オフライン）

<p>
  <a href="README.md">简体中文</a> ·
  <a href="README.en.md">English</a> ·
  <strong>日本語</strong> ·
  <a href="README.ko.md">한국어</a>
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
  <a href="https://pandasir.github.io/ssh-guard/">公式サイト</a> ·
  <a href="#主な機能">主な機能</a> ·
  <a href="#ゼロトラストセキュリティアーキテクチャ">セキュリティアーキテクチャ</a> ·
  <a href="#クイックスタート">クイックスタート</a> ·
  <a href="#ビルドとパッケージング">ビルドとパッケージング</a> ·
  <a href="#環境変数とチューニング">チューニングとセキュリティ</a>
</p>

</div>

---

## 概要

**SSH-Guard** は、個人開発者と運用エンジニア向けの**ゼロトラスト・完全オフライン**ネイティブ SSH デスクトップクライアントです。**認証情報の露出を最小化する**ことを中心原則とし、マスターパスワードはディスクに書き込まず、ホストの秘密情報は SSH ハンドシェイクの間だけメモリ内で復号して直後にゼロ化します。ホスト指紋の TOFU / MITM 検証、危険コマンドのリアルタイム遮断、標準 `asciinema v2` によるセッション録画・再生も内蔵しています。

純粋な Go、[`MyGo`](https://github.com/egoist/mygo) ネイティブデスクトップフレームワーク、Ghostty ターミナルエンジン（`libghostty-vt`）、純 Go の SQLite で構築されています。セッションはプロセス内で対象サーバーへ直接接続し、ローカルネットワークポートを待ち受けません。ネイティブ描画と低メモリ常駐を両立します。

![SSH-Guard のワークスペース：ホスト一覧と複数のローカルターミナルタブ](website/assets/workspace.png)

<p align="center"><sub>ワークスペースの例：SSH ホストを管理し、複数のタブでローカルターミナルを使用できます。画像にはデモデータを使用しています。</sub></p>

## 主な機能

<table>
  <tr>
    <td width="50%" valign="top">
      <h3>🔐 ゼロトラストの封筒暗号化保管庫</h3>
      <p>マスターパスワードはメモリ内で <strong>Argon2id</strong>（<code>t=3</code> / <code>64 MiB</code> / <code>p=4</code>）により 256-bit KEK を導出し、ディスクには一切書き込みません。各ホストのパスワード、秘密鍵、秘密鍵のパスフレーズは、それぞれ独立したランダムな 256-bit DEK と <strong>AES-256-GCM</strong> の封筒暗号化で SQLite に保存されます。ハンドシェイク完了時、30 分間のアイドルまたは最大 8 時間のセッションによる自動ロック時、手動ロック時、終了時にメモリを直ちにゼロ化します。</p>
    </td>
    <td width="50%" valign="top">
      <h3>⚡ 純 Go ネイティブデスクトップ + Ghostty ターミナル</h3>
      <p><code>MyGo</code> + <code>libghostty-vt</code> によるネイティブ UI とターミナル描画。プロセス内接続のためローカルポートを公開しません。複数タブの同時 SSH セッション、ローカルログインシェル（同一ホストで複数可）、リアルタイムのホスト検索、ネイティブの秘密鍵ファイル選択、インライン再接続、純 Go SQLite によるクロスプラットフォームビルドに対応します。</p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>🪶 徹底した低メモリとアイドル時の回収</h3>
      <p>macOS では GPU 描画を既定で有効化。Windows ではドライバーの常駐メモリを抑えるため CPU ソフトウェア描画（<code>MYGO_GPU=0</code>）を既定とし、<code>MYGO_GPU=1</code> で GPU 描画に戻せます。既定の静止カーソル、<code>libghostty-vt</code> の遅延読み込み、タブあたり 256 KiB のスクロールバック上限、<code>GOGC=25</code>、定常状態の <code>GOMEMLIMIT=28 MiB</code> によりメモリ使用量を抑制します。</p>
    </td>
    <td width="50%" valign="top">
      <h3>🛡️ TOFU ピン留めと MITM 遮断</h3>
      <p>ホストへの初回接続時はハンドシェイクを一時停止し、サーバーの <strong>SHA-256</strong> 公開鍵指紋を確認するダイアログを表示します（同時接続のタブは順番に確認待ちとなります）。以降の接続で指紋の変更を検出すると、セッションを即座に遮断し、<code>CRITICAL</code> レベルの <code>MITM_ALERT</code> セキュリティ監査記録を書き込みます。</p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>🚧 危険コマンドの誤操作ガード</h3>
      <p>ターミナル入力層で一般的な行編集操作を追跡し、シェルコマンド構文（引用符、ラッパーコマンド、複数行の貼り付け、ヒアドキュメントを含む）を解析します。同時に全画面切り替え（vim/less など）を監視し、エディタ内での誤遮断を防ぎます。重大なパターンに一致すると送信を遮断して <code>Ctrl+C</code> を送り、赤いバナーを表示し、<code>BLOCKED_CMD</code> 監査ログを書き込んで警告を出します。<br/><em>注：入力層のガードは「誤操作防止」の補助であり、リモートのエイリアス、スクリプト、履歴補完までは認識できません。サーバー側のセキュリティ境界ではありません。</em></p>
    </td>
    <td width="50%" valign="top">
      <h3>🎬 標準録画とストリーミング再生</h3>
      <p>SSH セッションの PTY 出力は暗号化された <code>.cast.enc</code> ファイルとして保存されます。保管庫のロックを解除すると、新しい録画と従来の平文 <code>.cast</code> を内蔵プレイヤーでストリーミング再生できます。<strong>1x / 2x / 4x</strong> の速度切り替え、一時停止、再開に対応しています。ほかの asciinema プレイヤーで再生するには、録画と保存先を選び、平文の <code>.cast</code> へのエクスポートを確定します。</p>
    </td>
  </tr>
</table>

<details>
<summary><strong>クリックして展開：内蔵の危険コマンドルール（ホストごとに個別に有効化可能）</strong></summary>

| ルール分類 | 代表的な遮断パターン |
| :--- | :--- |
| **ルートまたは重要パスの再帰削除** | `rm -rf /`、`rm --recursive --force /`、`rm -rf ~/`、`$HOME`、`cd / && rm -rf *`、`/etc`、`/usr`、`/var/*` など（`sudo`、`env`、`bash -c` などのラッパーに対応） |
| **重要パスの一括削除 / 移動** | `find / -delete`、`mv /etc ...` など、ルートやシステムの重要パスに対する破壊的操作 |
| **ディスクデバイスのフォーマット / 消去** | `mkfs*`、`wipefs`、`blkdiscard`、`shred`、`mkswap`、`sgdisk -Z`、`parted mklabel` |
| **低レベルブロックデバイスの上書き** | `dd ... of=/dev/sd*`、`/dev/vd*`、`/dev/nvme*`、`/dev/mmcblk*` |
| **ディスクデバイスへの直接書き込み** | `> /dev/sda`、`tee /dev/nvme0n1` などの生ブロックデバイスへの書き込み |
| **Fork 爆弾** | `:(){ :\|:& };:` および同等の再帰パイプ爆弾 |
| **重要パスの権限 / 所有者の再帰変更** | `chmod -R 777 /`、`chown -R ... /etc` など |
| **シャットダウン / 再起動コマンド** | `shutdown`、`reboot`、`poweroff`、`halt`、`init 0/6`、`systemctl reboot/poweroff` |
| **ファイアウォールルールの消去** | `iptables -F` / `--flush`、`nft flush ruleset` |

</details>

## ゼロトラストセキュリティアーキテクチャ

```mermaid
flowchart TB
    subgraph Vault["ゼロトラスト保管庫 (internal/crypto)"]
        direction LR
        MP["マスターパスワード"] -->|"Argon2id (t=3, 64 MiB, p=4)"| KEK["メモリ内 KEK（ディスクに残さない）"]
        KEK -.->|"AES-256-GCM でアンラップ"| DEK["一時 256-bit DEK"]
    end

    SQLite[("SQLite WAL (0600) · Hosts / KnownHosts / Audit")] -->|"暗号化された封筒"| DEK

    subgraph DesktopUI["ネイティブデスクトップ層 (internal/desktopui)"]
        Desktop["MyGo ネイティブ UI + libghostty-vt（プロセス内ネイティブ接続）"]
    end

    subgraph SSHCore["SSH セッションコア (internal/sshproxy)"]
        direction LR
        TOFU["TOFU / MITM 指紋検証"]
        Guard["CommandGuard 危険コマンドガード"]
        Rec["CastRecorder (asciinema v2)"]
    end

    DEK -->|"ハンドシェイク時に復号し、直ちにゼロ化"| SSHCore
    Desktop <-->|"プロセス内メモリチャネル"| SSHCore
    SSHCore -->|"SSH PTY (xterm-256color)"| Target["リモート SSH サーバー"]
    Rec -->|"PTY 出力を暗号化"| Cast[("ローカル .cast.enc 録画")]
```

> [!IMPORTANT]
> **鍵ライフサイクルの保証**：復号されたパスワード、秘密鍵、パスフレーズは、単一の SSH ハンドシェイク呼び出しスタック内にのみ存在します。ハンドシェイクの成功・失敗にかかわらず、戻る前に `Zeroize` がバイト単位で上書きしてゼロ化します。**30 分**を超えるアイドル、ロック解除から**8 時間**の経過、手動ロック、またはプログラム終了時には、すべてのセッションとメモリ内 KEK を直ちに破棄し、SQLite の `PRAGMA shrink_memory` と `debug.FreeOSMemory()` を実行します。

## クイックスタート

### 方法 1：ビルド済みリリースをダウンロード（推奨）

[**GitHub Releases**](https://github.com/pandasir/ssh-guard/releases) にアクセスし、お使いのプラットフォーム向けの成果物をダウンロードして `SHA256SUMS.txt` を確認してください：

| プラットフォームと形態 | リリースファイル名 | 説明 |
| :--- | :--- | :--- |
| **macOS 13+ (Apple Silicon)** | `SSH-Guard-macOS-arm64.dmg` | ネイティブデスクトップ版インストールイメージ（署名済み `libghostty-vt.dylib` を内蔵） |
| **Windows 10/11 インストーラー (x64)** | `SSH-Guard-Windows-amd64-installer.exe` | スタートメニューのショートカットとアンインストーラーを含む NSIS セットアップウィザード（`ghostty-vt.dll` を内蔵） |
| **Windows 10/11 ポータブル版 (x64)** | `SSH-Guard-Windows-amd64-portable.exe` | 100% オフラインのインストール不要単一ファイル。初回接続時に `ghostty-vt.dll` を検証して展開 |

#### パッケージマネージャー（macOS / Windows）

- **macOS (Homebrew Tap)**：

  ```bash
  brew install --cask pandasir/tap/ssh-guard
  ```

- **Windows (Scoop Bucket・ポータブル版)**：

  ```powershell
  scoop bucket add pandasir https://github.com/pandasir/scoop-bucket
  scoop install pandasir/ssh-guard
  ```

- **Windows (Winget・NSIS インストーラー、`microsoft/winget-pkgs` 初回登録後に利用可能)**：

  ```powershell
  winget install pandasir.SSH-Guard
  ```

> メンテナー設定：公開リポジトリ `pandasir/homebrew-tap` と `pandasir/scoop-bucket` を作成し、`PACKAGE_MANAGER_TOKEN` シークレットを設定します。ローカル生成および初回 `microsoft/winget-pkgs` 提出用マニフェストは `go run ./scripts/generate-package-manifests -version v<version> -checksums SHA256SUMS.txt -out-dir dist/package-manifests` で生成できます。初回 Winget PR のマージ後、`WINGET_TOKEN` とリポジトリ変数 `WINGET_ENABLED=true` を設定してください。

#### インストールと信頼性について

Linux 版は Ubuntu 24.04 LTS の X11 セッションで動作します。`uname -m` が `x86_64` なら amd64、`aarch64` なら arm64 のアーカイブを選びます。`libgtk-3-0t64` と `fonts-noto-cjk` をインストールし、同じリリースの `SHA256SUMS.txt` で照合してください。専用ディレクトリに展開し、`./ssh-guard` を起動します。ターミナルライブラリは同梱されています。既定のデータ保存先は `${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard` です。SSH セッション内で転送ルールを手動で開始すると、ループバックで待ち受けます。

1. **公式 Release からダウンロード**：同じ [GitHub Release](https://github.com/pandasir/ssh-guard/releases) ページから、環境に合ったパッケージと `SHA256SUMS.txt` をダウンロードします。macOS ではディスクイメージを開き、アプリを「アプリケーション」フォルダにドラッグします。Windows ではインストーラーまたはポータブル版を選択できます。
2. **ダウンロードを検証**：ダウンロード先のディレクトリで該当するコマンドを実行し、出力されたハッシュ値を `SHA256SUMS.txt` の同じファイル名の値と一文字ずつ比較します。Windows の例はポータブル版です。インストーラーの場合はファイル名を置き換えてください。

   ```bash
   # macOS
   shasum -a 256 SSH-Guard-macOS-arm64.dmg
   ```

   ```powershell
   # Windows PowerShell
   Get-FileHash .\SSH-Guard-Windows-amd64-portable.exe -Algorithm SHA256
   ```

   一致しない場合は実行せず、公式 Release から再度ダウンロードしてください。チェックサムはファイルが一覧と一致することを確認するものです。ファイルと一覧の両方が差し替えられた場合、発行元の身元を証明することはできません。
3. **macOS での初回起動**：現在のオープンソースビルドは Apple の公証を受けていないため、Gatekeeper に起動を阻止される場合があります。入手元とチェックサムを確認したうえで、システム設定の「プライバシーとセキュリティ」に表示される通知を確認し、開く操作を選択できます。それでも開けない場合は、ダウンロードまたはクローンしたリポジトリの [`scripts/fix-mac-gatekeeper.sh`](scripts/fix-mac-gatekeeper.sh) を確認して実行することもできます：

   ```bash
   ./scripts/fix-mac-gatekeeper.sh /Applications/SSH-Guard.app
   ```

   このスクリプトはアプリの隔離属性を削除し、ローカルで再署名して署名の整合性を検証します。デフォルトでは ad-hoc 署名を使用し、**Apple の公証を取得することも、発行元の身元を検証することもありません**。実行前にスクリプトの内容を確認してください。

アプリに使用状況のテレメトリーはありません。更新確認はユーザーが手動で開始し、HTTPS で更新情報を取得します。SSH セッションは指定されたサーバーに接続します。SSH 録画はローカルに保存され、端末出力に機密情報が含まれる場合があるため、適切に保管してください。

### 方法 2：ソースから実行

#### 動作環境

- **Go 1.27+**（`mygo` CLI は `go.mod` の `tool` ディレクティブで固定されており、`go tool mygo` で呼び出します）
- 対応ホスト OS：
  - **macOS**：macOS 13.0+（Apple Silicon）
  - **Windows**：Windows 10 (1809+) / Windows 11（x64）

#### クローンして開発モードを起動

```bash
git clone https://github.com/pandasir/ssh-guard.git
cd ssh-guard

# MyGo ネイティブデスクトップの開発モードを起動
go run ./scripts/with-mygo-patch tool mygo dev
```

#### ローカルターミナル

保管庫のロックを解除した後、空白のワークスペースで **「>_ ローカルターミナルを開く」**、またはタブバー右側の **「+ ターミナル」** を使うと、同じ Ghostty タブパネル内に複数の独立したローカルログインシェルを開けます（`#1 / #2 / ...` と安定した番号が付き、ステータスバーにシェルタイトルが表示され、終了後はその場で「ターミナルを再起動」できます）。ローカルターミナルは `.cast` 録画を書き込まず、SSH 監査を生成せず、TOFU と危険コマンドガードの対象外です。保管庫のロックまたはアプリ終了時に自動で閉じられます。

#### SFTP によるリモートファイル操作

macOS（Apple Silicon）または Windows（x64）で、SFTP が有効な SSH ホストに接続し、タブのステータスバーで「远程文件」（リモートファイル）を選択します。リモートディレクトリを閲覧し、現在のディレクトリにローカルファイルを 1 個アップロードしたり、選択した通常ファイルを指定先にダウンロードしたりできます。

- 新規アップロードには OpenSSH の `hardlink@openssh.com` v1 が必要です。上書きには `posix-rename@openssh.com` v1 が必要です。サーバーやファイルシステムが安全な書き込みを拒否した場合は、エラーが表示されます。
- 上書きには確認が必要です。新しいファイルには個人用のアクセス権が設定され、元の所有者、アクセス権、ACL が変わる場合があります。検出したシンボリックリンクや特殊ファイルは転送できません。SFTP v3 では確認後にリモートパスが変わらないことは保証できません。
- キャンセルや切断後に一時ファイルが残る場合があります。サーバーから最終書き込みの応答がない場合は、再接続して画面に表示された保存先を確認してください。転送内容は端末の録画に含まれません。


## ビルドとパッケージング

### macOS（Apple Silicon）ワンコマンドビルド

```bash
chmod +x scripts/*.sh

# 1 コマンドで完結：競合検出（-race）付きユニットテスト → MyGo Vet → macOS .app / .dmg のビルドと署名検証
./scripts/build-mac-m4.sh

# ネイティブデスクトップ版を起動
open dist/mygo/darwin-arm64/SSH-Guard.app
```

### macOS から Windows デスクトップ版をクロスコンパイル（NSIS インストーラー + オフラインポータブル単一ファイル）

```bash
# macOS で NSIS インストーラーを生成する場合は、先に makensis をインストール
brew install makensis

# NSIS 標準インストーラーと 100% オフラインの portable.exe を同時に生成
make build-desktop-win-nsis
```

ビルド成果物は `dist/mygo/windows-amd64/` に出力されます：
- `ssh-guard-setup-*-amd64.exe`：セットアップウィザード、スタートメニューのショートカット、アンインストーラーを含む NSIS インストーラー（`SSH-Guard.exe` と `ghostty-vt.dll` を内蔵）
- `SSH-Guard-Windows-amd64-portable.exe`：100% オフラインのインストール不要単一ファイルデスクトップ版

### Windows（PowerShell）でのローカルビルド

```powershell
# 1 コマンドでテスト、Windows NSIS インストーラー、オフラインポータブル単一ファイルのビルドを完結
.\scripts\build-windows.ps1

# オフラインポータブル版を起動
.\dist\mygo\windows-amd64\SSH-Guard-Windows-amd64-portable.exe
```

### Makefile コマンド早見表

| コマンド | 説明 |
| :--- | :--- |
| `make test` | 競合検出（-race）付きの全ユニットテストを実行 |
| `make vet` | MyGo ネイティブ UI の静的解析を実行 |
| `make dev-desktop` | MyGo ネイティブデスクトップのホットリロード開発モードを起動 |
| `make build-desktop-mac-m4` | macOS ARM64 ネイティブデスクトップ版をビルドして厳格に検証（`.app` + `.dmg`） |
| `make build-desktop-win-nsis` | Windows NSIS インストーラーとオフラインポータブル単一ファイルをビルド |
| `make fix-mac-sign` | ローカルビルドの `.app` の macOS 隔離属性を削除し、再署名して検証 |
| `make clean` | `bin/`、`dist/`、`.mygo/` などのビルド成果物とキャッシュを削除 |

### GitHub Actions による自動ビルドとリリース

リポジトリには [`.github/workflows/build-release.yml`](.github/workflows/build-release.yml) が組み込まれています。`v*` タグをプッシュすると、Go 1.27 環境で macOS と Windows のデスクトップ成果物を並列ビルドし、署名付きオンラインアップデートアーカイブ / 差分パッチ / マニフェスト（`ssh-guard-*-<target>.tar.gz`、`*.delta`、`update-<target>.json`）を生成、`SHA256SUMS.txt` を集約して GitHub Release を作成します：

```bash
git tag v0.7.0
git push origin v0.7.0
```

GitHub の **Actions** ページから `workflow_dispatch` で手動ビルドを実行し、Artifacts をダウンロードすることもできます。

#### アプリ内アップデート署名鍵の設定とリリースチェックリスト

SSH-Guard のアプリ内アップデートは既定で**バックグラウンドのサイレント通信を行いません**。「SSH-Guard について -> アップデートを確認」またはメニューバーの「アップデートを確認...」を手動でクリックした場合にのみ、システムプロキシ / `HTTPS_PROXY` 経由で GitHub Releases を確認し、バイナリに組み込まれた Ed25519 公開鍵で署名を必ず検証します（Windows ポータブル版は更新の有無を確認して GitHub Releases のダウンロードページを開くだけです）。

1. **Ed25519 署名鍵ペアを一度だけ生成（秘密鍵は絶対に Git にコミットしない）**：
   ```bash
   go tool mygo keygen
   ```
   - 生成された公開鍵 `mygo-update.pub` の内容を `mygo.json` の `updates.publicKey` フィールドに設定します。
   - 生成された秘密鍵 `mygo-update.key` の内容を GitHub リポジトリの Secret `MYGO_UPDATER_PRIVATE_KEY` に保存します（オフラインのパスワードマネージャーにもバックアップしてください。秘密鍵を失うと旧バージョンからのオンラインアップデートができなくなります）。
2. **リリース前のバージョン同期チェックリスト**：
   - `mygo.json` の `"version"` フィールドを更新；
   - `internal/desktopui/about_modal.go` の `appFallbackVersion` を更新；
   - リポジトリルートの `CHANGELOG.md` に対応する `## <version>` セクションを追加（`go tool mygo build` が自動的に抽出し `update-<target>.json` に書き込みます）；
   - 対応する `v<version>` タグをプッシュしてリリースをトリガー。

## 環境変数とチューニング

### 環境変数一覧

| 変数名 | 対象範囲 | 既定の動作と説明 |
| :--- | :--- | :--- |
| `SSH_GUARD_DATA_DIR` | 全プラットフォーム | データベースと録画ディレクトリをカスタマイズ（既定の設定ディレクトリを上書き） |
| `MYGO_GPU` | Windows | 未設定時は `MYGO_GPU=0`（CPU ソフトウェア描画、低メモリ）が既定。`1` に設定すると GPU ハードウェア描画に戻る |
| `MYGO_GHOSTTY_VT` | 全プラットフォーム / ポータブル版 | カスタム `libghostty-vt` / `ghostty-vt.dll` 動的ライブラリのパスを手動指定 |
| `GOGC` | 全プラットフォーム | 既定は `25`。明示的に設定した値が優先される |
| `GOMEMLIMIT` | 全プラットフォーム | 定常状態の既定は `28 MiB`（Argon2id でロック解除する瞬間だけ `96 MiB` に一時的に引き上げ、直後に OS へ返却） |

> [!NOTE]
> **Windows で GPU 描画に戻す例（PowerShell）**：高解像度ディスプレイで GPU ハードウェア描画を好む場合は、環境変数で明示的に有効化できます：
> ```powershell
> $env:MYGO_GPU = "1"
> .\SSH-Guard.exe
> ```

### データ保存パス

- **既定のデータディレクトリ**：
  - macOS：`~/Library/Application Support/SSH-Guard`
  - Windows：`%AppData%\SSH-Guard`
  - サイドバー下部の **「データディレクトリ」** をクリックすると開けます。新しい録画は `.cast.enc` 形式です。アップグレード後も従来の平文 `.cast` を再生できます。平文エクスポートは現在のユーザーだけがアクセスできる権限で作成されます。
- **Windows ポータブル版のランタイムキャッシュ**：`SSH-Guard-Windows-amd64-portable.exe` は、最初の SSH 接続、ローカルターミナルの起動、または録画再生時にのみ、内蔵の `ghostty-vt.dll` をストリーミング SHA-256 で検証し、`%LocalAppData%\SSH-Guard\natives\ghostty-vt-<sha256 の先頭 12 文字>.dll` へアトミックに展開します。ロック画面とホスト管理画面ではランタイムライブラリのオーバーヘッドはゼロです。

## プロジェクト構成

```text
ssh-guard/
├── main.go                          # MyGo ネイティブデスクトップのエントリポイントと低メモリ実行時設定
├── mygo.json                        # MyGo クロスプラットフォームアプリのメタデータとパッケージ設定（macOS 13+ / Windows NSIS）
├── Makefile                         # テスト、静的解析、デスクトップビルドのショートカット
├── resources/icon.png               # クロスプラットフォームアプリアイコン
├── internal/
│   ├── crypto/                      # Argon2id KEK + AES-256-GCM 封筒暗号化保管庫とメモリゼロ化
│   ├── store/                       # 純 Go SQLite (WAL) 永続化層（ホスト、指紋、監査、録画）
│   ├── sshproxy/                    # SSH セッションコア (DialSession/LiveSession)、TOFU/MITM、コマンドガード、ストリーミング .cast 入出力
│   └── desktopui/                   # MyGo ネイティブデスクトップ UI（ロック解除、マルチタブ Ghostty、TOFU キュー、監査/再生、ポータブル DLL 展開）
├── scripts/                         # macOS / Windows のワンコマンドビルドと Gatekeeper 署名修復スクリプト
└── .github/workflows/               # GitHub Actions によるマルチプラットフォームデスクトップビルドとリリースパイプライン
```

## ライセンス

本プロジェクトは [MIT License](LICENSE) でオープンソース公開されています。Issue と Pull Request を歓迎します。
