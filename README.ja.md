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
- **Ubuntu (DEB)**　リリースに `.deb` がある場合は、`dpkg --print-architecture` でアーキテクチャを確認し、対応するファイルをダウンロードして検証します。保存先で `sudo apt install ./ssh-guard_2.1.0_amd64.deb` を実行してください。ファイル名は実際のものに置き換えてください。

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

### 単一ホストの AI 診断

保存済みの Linux ホストに接続し、**Terminal → AI Diagnosis** または左側の星形アイコンから診断を開きます。診断にはストリーミングでのツール呼び出しに対応した Chat Completions モデルが必要です。テキスト専用モデルでは **Ask** に切り替えてください。

1. 調べたいことを入力し、**Review checks** を選びます。**Resources to inspect** で systemd のサービス名、Docker コンテナ名、絶対パスを確認し、不要な項目のチェックを外します。項目を開くと操作内容を確認できます。時間や回数は **Limits** で絞り込めます。
2. ホスト、モデル、送信先、マスク済みの初回リクエストを確認します。初期設定では毎回 **Send** を押して送信します。自動送信を使う場合は、**Approve and send** を押す前に **Auto-send selected metrics** を有効にし、項目ごとに共有範囲を選びます。自動送信はマスク済みの目的、チェック ID、状態、承認した数値に限られます。ログ、設定、端末出力の原文は個別に確認します。
3. 診断は現在の接続の独立したチャネルで読み取り専用の操作を行います。パネルを閉じても診断は続き、コマンドガードが承認を求めた場合は待機します。一時停止、自動送信の取り消し、タスクの停止が可能です。

- **コマンドの失敗**　シェルが OSC 133 でゼロ以外の終了コードを返したら、コマンド横のアイコンかコマンドパレットの **Diagnose failed command** で終了コード、所要時間、出力を確認します。履歴がオフの場合や出力範囲が不明な場合は、出力を選択して **Add Context → Terminal Selection** で追加します。
- **負荷の上昇**　**Resource Monitor** で CPU またはメモリの使用率が 2 回連続で 90% 以上になると、該当項目の横にアイコンが表示されます。クリックするか、コマンドパレットの **Diagnose high CPU usage** または **Diagnose high memory usage** を選ぶと、2 回分の時刻と測定値を下書きに取り込めます。承認までは端末内で処理します。
- **ディスク容量**　**Directory** に `/var` を指定すると、マウント先の容量と inode を確認できます。ファイルの論理サイズを同じファイルシステム内で最大 3 階層、512 項目まで集計します。結果を開くと集計できなかった範囲がわかります。
- **Nginx の断続的な 502**　**Service** に `api-b.service` を入力し、アクセスログと upstream を含む設定ファイルを指定します。直近 10 分のエラーに `service=api-b upstream=127.0.0.1:8002` が記録され、設定の `server` 行に `# service=api-b` があれば、同じインスタンスとして照合できます。ログの対象期間、起動時刻、メインプロセスの待受ポートを照合し、実際のポートが `8102` ならどちらが正しいか確認します。

診断 1 回の上限は 5 分、チェック 8 回、モデルへのリクエスト 10 回です。ログは末尾 32 KiB、設定ファイルは最大 32 KiB まで読み取ります。**Add Context → Command Output** で最近のコマンドを選ぶか、直近の行数を指定できます。終了後は **Follow up** で引き継ぐ情報を選び、改めて許可を確認します。

### 単一ホストの修復

上記の 502 の診断結果で **Agent** を選びます。**Expected port 8102** では `api-b` の upstream を `8002` から `8102` に変更する差分を確認できます。`8002` を選ぶとアプリ側の待受設定を確認できます。SFTP エディターでは選択範囲を **Agent revision** で修正して差分を個別に確認するか、手で編集した下書きを **Review in Agent** でタスクに渡します。

1. バックアップ先には、対象ファイルと所有者が同じで、サービスの設定読み込み範囲外にあるリモートの既存ディレクトリ（`0700`）を指定します。プロキシサービスと稼働中の Nginx のメイン設定を確認し、**Preview plan** で差分全体とコマンドを確認します。バックアップと保存、`nginx -t`、再読み込み、検証を順に選び、**Approve selected** で承認します。失敗すると停止します。再起動には別途承認が必要です。
2. **Verify traffic** でアクセスログ、ルート（例 `/api/orders`）、インスタンス、ポートを指定します。初期設定では 60 秒以内に対象に届いた実リクエストが 3 件以上あり、すべて 2xx であることを確認します。件数不足は **Unverified** と表示されます。手動で変更した後は **Verify current state** で検証できます。
3. **Unknown outcome** の場合は再接続し、**History → Inspect** で照合します。稼働中という情報だけでは再読み込みの成功は判定できません。ロールバック時は逆差分を確認し、改めて承認します。復元前に現行版もバックアップします。リモートのバックアップ（`0600`）は **Delete backup** を個別に承認するまで保持されます。

初版では 1 MiB 以下の UTF-8 テキストファイル 1 件と、メイン設定を確認できる Nginx の操作に対応します。インストール、更新、その他のデプロイや一般的なファイル整理は手動で行ってください。

### ホストのメモリと運用手順

ホストのメモリは初期設定でオフです。AI を有効にしてホスト鍵を確認し、保存済みホストを右クリックして **Host memory → Enable host memory** を選びます。

1. 502 のタスクが終了したら、サイドバーで **Memory and runbooks → Remember…** を開きます。プロジェクト名を入力し、症状、仮説、検証結果を確認して、残す項目を選び **Save selected** を押します。ディレクトリは個別に選択します。**Host memory → Tasks** でチェックを含む記録を開き、**Save as runbook** を選ぶと、順序、実行条件、停止条件を編集できます。
2. 同じホストに再接続し「502 が再発した」と入力すると、アプリがこの端末内の記録を検索します。参照するたびにプロジェクトと日付で必要な項目を選び、マスク済みの送信内容を確認します。元の情報源と現在の接続のうち、最も厳しいモデルアクセス制限が適用されます。
3. タスクを閉じ、AI サイドバーで **Memory and runbooks → Host memory… → Runbooks** を開きます。手順を選んで **Diagnose** または **Agent** を押し、今回のサービス名とログ・設定ファイルのパスを入力します。初期設定では **Approve checks** を押し、送信のたびに内容を確認して **Send** を押します。ポートが一致すれば前回の仮説を除外できます。**Agent** モードで差異が残る場合は、チェック終了後にもう一度 **Agent** を押し、意図したポートを確認して変更を個別に承認します。

**Host memory** で記録を開き **Delete** を押すと個別に削除でき、**Clear memory** で全件削除できます。**Enable host memory** をオフにしても、端末内の暗号化された記録は閲覧・削除できます。ホストの削除、アドレス・ポート・ユーザー名の変更、信頼済みホスト鍵の削除・変更で、そのホストのメモリは自動的に消去されます。オフラインバックアップの復元後もメモリは空になります。

### 時間を指定した監視

初期設定では 30 秒間隔で 10 分間測定し、最長 30 分間監視できます。実行中のバージョンは systemd の `StatusText=version=1.2.3` から取得します。上流ポートを比較するには `server` 行に `# service=api-b` を付けます。アクセスログには時刻、ステータス、ルート、サービスを記録します（例 `2027-01-02T10:00:00Z status=502 route=/api/orders upstream=127.0.0.1:8002 service=api-b`）。

1. **AI Diagnosis** で **Observe** を選びます。**History** で成功した再読み込みや再起動の横の **Observe** を押すと、確認済みのリリース時刻を使えます。**Memory and runbooks → Host memory… → Runbooks** で手順を開き、**Observe** を選ぶこともできます。
2. **Service and version** と **HTTP error rate** を選び、サービス（例 `api-b`）、アクセスログ、業務ルート（例 `/api/orders`）を入力します。ポートは任意です。設定を比較するには **Nginx upstream port** を選び、設定ファイルのパスを入力します。**Wait for release** または **Start now** を選び、**Review plan** で間隔、上限、通知条件を確認して **Approve observation** を押します。リリース待ちの場合は、公開時に **Mark release** を押して前後の測定を区切ります。
3. 初期設定では最後に HTTP ログを読み取り、異常時だけ通知します。**Hide** で閉じ、サイドバーの **Observations** から戻れます。**Stop observation** で停止すると **Summary and export** で要約を確認できます。**Close task** でタスクを消去します。有効なリクエストがなければエラー率は未検証です。

モデルに分析を依頼するには、**Interpret** でマスク済みの内容を確認し、**Send** を押します。単一ホストの監視中は **Auto-interpret new incidents** で項目と回数を限定できます。複数ホストの分析は送信ごとに承認します。

### 複数ホストの AI 診断

AI を有効にし、保存済みホストまたは一括実行の結果を選択して **AI Diagnostics** を開きます。ディスクと inode の使用率をマウント先ごとに比較し、カーネルバージョン別にグループ化できます。値を選ぶと元の出力行を確認できます。

質問を入力し、**Create Plan** で送信先とマスク済みの内容を確認してから送信します。対象ホストと踏み台のうち最も厳しい制限が適用されます。コマンドと条件を確認し、実行する項目を個別に承認します。プレビューの有効期限は 1 分で、変更や再試行の際は再承認が必要です。**Analyze Results** で変更・検証・復旧案を確認し、**Report** で Markdown を書き出せます。タスクを閉じるか保管庫をロックするとタスクの内容が消去されます。

複数のホストを選び、**AI Diagnostics → Compare over time** で同じ期間、サービス、ログの範囲を確認して承認します。C だけが 502 を返す場合は、指標ごとに C と比較先の A または B を選びます。根拠を開いて最初の異常区間、リクエスト数、サービスのバージョン、上流ポートを比較します。リクエストがないホストは未検証です。**Investigate** で単一ホストの対象と権限を改めて確認します。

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
