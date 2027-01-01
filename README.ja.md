<div align="center">

<img src="resources/icon.png" width="112" height="112" alt="SSH-Guard Logo" />

# SSH-Guard

**オープンソースの SSH デスクトップクライアント。危険なコマンドを Enter の前に止めます**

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
  <a href="LICENSE">
    <img src="https://img.shields.io/github/license/pandasir/ssh-guard?style=flat-square&color=d29922" alt="MIT License" />
  </a>
</p>

<p>
  <a href="https://pandasir.github.io/ssh-guard/">公式サイト</a> ·
  <a href="#主な機能">主な機能</a> ·
  <a href="#インストールと使い方">インストール</a> ·
  <a href="#ソースからビルド">ソースからビルド</a> ·
  <a href="#設定とデータディレクトリ">設定とデータディレクトリ</a>
</p>

</div>

---

**SSH-Guard** は、セキュリティとローカルプライバシーを重視したクロスプラットフォームのネイティブ SSH デスクトップクライアントです。ホスト設定、認証情報、セッション録画はすべてローカルに暗号化保存され、クラウドサービスに依存せず、デフォルトでネットワークポートを待ち受けません。

![SSH-Guard ワークスペース](website/assets/workspace.png)

---

## 主な機能

- **ローカル暗号化ボールト**：マスターパスワードでロック解除し、自動ロックや手動ロック、オフライン暗号化バックアップと復元に対応。
- **ホスト・認証管理**：グループ、タグ、リアルタイム検索で管理でき、`~/.ssh/config` からのインポートに対応。パスワード、秘密鍵、共有鍵ストア、OpenSSH ユーザー証明書、ローカル SSH Agent、Keyboard-Interactive 認証をサポート。
- **マルチタブ・分割ターミナル**：マルチタブと最大 4 ペインの縦横分割、スクロールバック検索、オフラインコマンドスニペット、マルチタブのローカルシェルに対応。
- **接続・操作保護**：初回接続時のホスト指紋確認と変更時の自動ブロック、危険コマンド誤操作ガード（カスタムルール・ホスト別例外対応）、エクスポート可能なセキュリティ監査ログを搭載。
- **セッション録画・再生**：SSH セッションをローカルで暗号化録画し、アプリ内での倍速再生（`1x` / `2x` / `4x`）および標準 `.cast` エクスポートに対応。
- **踏み台・プロキシ・ポートフォワード**：多段接続、対話型バスティオン/ゲートウェイコマンド、HTTP/SOCKS5 初段プロキシ、ローカル（`-L`）・リモート（`-R`）・ダイナミック（`-D`）ポートフォワードに対応。
- **SFTP リモートファイル**：ターミナル横のファイルドロワーからディレクトリ移動、ドラッグ＆ドロップアップロード、一括転送、テキストのインライン編集、作成/名前変更/削除、パーミッション変更が可能。

---

## インストールと使い方

### ダウンロード

[GitHub Releases](https://github.com/pandasir/ssh-guard/releases) から対応プラットフォームのパッケージをダウンロードし、`SHA256SUMS.txt` で検証してください：

| プラットフォーム | ファイル名 | 備考 |
| :--- | :--- | :--- |
| **macOS 13+ (Apple Silicon)** | `SSH-Guard-macOS-arm64.dmg` | ネイティブデスクトップ版ディスクイメージ |
| **macOS 13+ (Intel)** | `SSH-Guard-macOS-amd64.dmg` | ネイティブデスクトップ版ディスクイメージ |
| **Windows 10/11 (x64)** | `SSH-Guard-Windows-amd64-installer.exe` | インストーラー版 |
| **Windows 10/11 ポータブル (x64)** | `SSH-Guard-Windows-amd64-portable.exe` | インストール不要の単一ファイル版 |
| **Ubuntu 24.04 LTS (X11, amd64 / arm64)** | `ssh-guard_<version>_<arch>.deb` | APT で依存パッケージもインストール |
| **Linux (amd64 / arm64)** | `ssh-guard-<version>-linux-<arch>.tar.gz` | Ubuntu 24.04 LTS (X11) 向け |

### パッケージマネージャー

- **macOS (Apple Silicon · Homebrew)**：
  ```bash
  brew install --cask pandasir/tap/ssh-guard
  ```
- **Windows (Scoop・ポータブル版)**：
  ```powershell
  scoop bucket add pandasir https://github.com/pandasir/scoop-bucket
  scoop install pandasir/ssh-guard
  ```
- **Ubuntu (DEB)**　リリースに `.deb` がある場合は、`dpkg --print-architecture` でアーキテクチャを確認し、対応するファイルをダウンロードして検証します。保存先で `sudo apt install ./ssh-guard_1.7.2_amd64.deb` を実行してください。ファイル名は実際のものに置き換えてください。

### 初回起動時の注意

- **macOS**：オープンソースビルドは Apple の公証を受けていません。「システム設定 → プライバシーとセキュリティ」から許可するか、リポジトリ内で `./scripts/fix-mac-gatekeeper.sh /Applications/SSH-Guard.app` を実行してローカル署名を適用してください。
- **Linux アーカイブ版**：実行前に GTK 3 と CJK フォントをインストールしてください（Ubuntu 24.04 の例）：
  ```bash
  sudo apt install libgtk-3-0t64 fonts-noto-cjk
  ```

---

## ソースからビルド

**Go 1.27+** と **Git** が必要です：

```bash
git clone https://github.com/pandasir/ssh-guard.git
cd ssh-guard

# 開発モードを起動
make dev-desktop
```

主なコマンド：

| コマンド | 説明 |
| :--- | :--- |
| `make test` | ユニットテストを実行 |
| `make vet` | 静的チェックを実行 |
| `make build-desktop-mac` | 使用中の Mac に合わせてアプリと `.dmg` をビルド |
| `make build-desktop-mac-intel` | Intel Mac 向けにビルド（amd64） |
| `make build-desktop-mac-m4` | Apple シリコン向けにビルド（arm64） |
| `make build-desktop-win-nsis` | Windows インストーラーとポータブル版をビルド（クロスコンパイル時は `makensis` が必要） |
| `make build-desktop-linux` | Linux amd64 / arm64 の DEB パッケージとアーカイブをビルド |

---

## 設定とデータディレクトリ

### デフォルトのデータディレクトリ

- **macOS**：`~/Library/Application Support/SSH-Guard`
- **Windows**：`%AppData%\SSH-Guard`
- **Linux**：`${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard`

サイドバー下部の「その他」（More）から「データディレクトリ」（Data Directory）を選択すると開きます。以下の環境変数でパスを指定することもできます。

| 環境変数 | 説明 |
| :--- | :--- |
| `SSH_GUARD_DATA_DIR` | データベースと録画の保存先ディレクトリを指定 |
| `MYGO_GPU` | Windows で `1` に設定すると GPU ハードウェアレンダリングを有効化 |

---

## License

本プロジェクトは [MIT License](LICENSE) のもとで公開されています。Issue や Pull Request を歓迎します。
