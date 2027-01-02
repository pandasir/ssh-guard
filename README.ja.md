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

**SSH-Guard** はクロスプラットフォームのネイティブ SSH デスクトップクライアントです。ホスト設定は端末内に保存し、認証情報、コマンドスニペット、セッション録画はローカルで暗号化します。クラウドサービスは不要で、ポート転送は初期設定でオフです。

![SSH-Guard ワークスペース](website/assets/workspace.png)

---

## 主な機能

- **ローカルボールト**　マスターパスワードで解除し、手動または一定時間操作がないときにロックできます。オフラインで暗号化バックアップを作成、復元できます。
- **ホスト管理**　階層グループやタグでホストを検索できます。ホストやグループ全体をドラッグで移動できます。複数のホストを選ぶと、移動やタグの追加・削除をまとめて行えます。
- **設定のインポート**　`~/.ssh/config` の読み込みに対応しています。Xshell、FinalShell、SecureCRT、PuTTY、MobaXterm、Tabby、WindTerm からはホスト名、アドレス、ポート、ユーザー名、グループを取り込めます。認証情報は別途設定してください。
- **SSH 認証**　パスワード、秘密鍵、共有鍵ストア、OpenSSH ユーザー証明書、ローカル SSH エージェント、キーボード対話認証に対応しています。
- **ターミナルとワークスペース**　ローカルシェルと SSH をタブで開き、スクロールバックを検索できます。SSH タブは最大 4 ペインに分割できます。接続先に `tmux` があれば、セッションを作成・デタッチし、ワークスペースの復元時に再接続できます。
- **一括実行**　`{{service}}` などのパラメーターを含む複数行のスクリプトを保存できます。ホストやグループを選び、値を展開したコマンドを実行前に確認し、ホストごとに結果を表示できます。
- **接続と操作の保護**　初回接続時にホストのフィンガープリントを確認し、変更時は接続をブロックします。危険なコマンドの検査ルールとホスト別の例外を設定し、監査ログをエクスポートできます。
- **録画と再生**　SSH セッションを 1 倍、2 倍、4 倍速で再生し、標準の `.cast` 形式で保存できます。
- **踏み台とトンネル**　多段接続、対話型踏み台、ゲートウェイコマンド、初段の HTTP/SOCKS5 プロキシに対応しています。ローカル（`-L`）・リモート（`-R`）・動的（`-D`）転送はタブを閉じてもバックグラウンドで継続できます。ロック解除時の自動起動はトンネルごとに選べます。ボールトをロックすると停止します。
- **SFTP ファイル管理**　左右のペインで同名のフォルダーを連動して開き、双方向のドラッグ＆ドロップやサーバー間のコピーができます。移動、名前変更、再帰削除、圧縮・展開、権限変更にも対応し、テキスト編集時は読み取り・書き込み・実行権限を保持します。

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

- **macOS (Homebrew)**：
  ```bash
  brew install --cask pandasir/tap/ssh-guard
  ```
- **Windows (Scoop・ポータブル版)**：
  ```powershell
  scoop bucket add pandasir https://github.com/pandasir/scoop-bucket
  scoop install pandasir/ssh-guard
  ```
- **Ubuntu (DEB)**　リリースに `.deb` がある場合は、`dpkg --print-architecture` でアーキテクチャを確認し、対応するファイルをダウンロードして検証します。保存先で `sudo apt install ./ssh-guard_2.0.1_amd64.deb` を実行してください。ファイル名は実際のものに置き換えてください。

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

### ターミナルの AI アシスタント

初期設定では AI はオフです。保管庫を解除し、**Terminal → AI Settings** で接続先と、必要に応じて API キーを入力します。**Fetch Models** で一覧を絞り込んでモデルを選ぶか、モデル名を直接入力します。**Test Connection** で接続を確認し、**Save** で保存します。

- **Local only** ではループバックに直接接続します。Ollama の場合は `http://127.0.0.1:11434/v1` とインストール済みのモデル名を指定します。認証が不要ならキーは空欄にします。
- **Allow** では OpenAI Chat Completions 互換サービスの HTTPS ベース URL（例 `https://api.openai.com/v1`）を指定します。ホスト、上位グループ、踏み台のうち最も厳しい制限が適用されます。

`⌘I`（Windows/Linux では `Ctrl+Alt+I`）でコマンドを生成できます。テキストを選択し、右クリックメニューまたはコマンドパレットからコマンドの説明、エラー分析、影響確認を選び、送信先とマスク済みの内容を確認して送信します。OSC 133 対応の SSH プロンプトが待機中なら、提案を下書きに挿入し、Enter でコマンドガードの検査を経て実行できます。ほかの端末ではコピーできます。

**Terminal → AI Chat** でサイドバーを開きます。ペインごとに直近の最大 8 往復（合計 256 KiB まで）をメモリで保持します。**Include Turn** と **Add Context** で今回参照する会話、出力、作業ディレクトリ、コマンド結果や履歴を選び、マスク済みの内容を確認して送信します。

**Complete Command with AI** で入力したコマンドの続きを提案できます。接続失敗時や経路診断後には原因の説明を依頼できます。SFTP エディターでは選択範囲を **AI Review** で確認し、差分を個別に採用してから保存します。録画一覧の **Summary** で区間を秒単位で指定し、要約を Markdown に書き出せます。

接続設定、キー、制限は端末内で暗号化されます。オフラインバックアップから復元した後は再設定してください。

### 複数ホストの AI 診断

AI を有効にし、保存済みホストまたは一括実行の結果を選択して **AI Diagnostics** を開きます。ディスクと inode の使用率をマウント先ごとに比較し、カーネルバージョン別にグループ化できます。値を選ぶと元の出力行を確認できます。

質問を入力し、**Create Plan** で送信先とマスク済みの内容を確認してから送信します。対象ホストと踏み台のうち最も厳しい制限が適用されます。コマンドと条件を確認し、実行する項目を個別に承認します。プレビューの有効期限は 1 分で、変更や再試行の際は再承認が必要です。**Analyze Results** で変更・検証・復旧案を確認し、**Report** で Markdown を書き出せます。タスクを閉じるか保管庫をロックするとタスクの内容が消去されます。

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
