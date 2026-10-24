# win-win-ime

Windows 上でグローバルなキーボードフックを張り、`Ctrl + 左Windowsキー` /
`Ctrl + 右Windowsキー` で日本語 IME を OFF / ON に切り替える CLI ツールです
(Mac の `Ctrl+Space` と操作感を揃えられるよう、既定の修飾キーは `Ctrl` に
しています)。低レベルフック (`WH_KEYBOARD_LL`) を使うため、Chrome に
フォーカスがあっても、WSL の vim を動かしている Windows Terminal に
フォーカスがあっても、同じように効きます。

## 機能

- `Ctrl + 左Windowsキー` で日本語 IME を OFF、`Ctrl + 右Windowsキー` で
  ON にするグローバルホットキー。`Ctrl` の代わりに `Shift` / `Alt` を
  使いたい場合は `-prefix` オプションで変更できます。既定ではこのキー入力は
  他アプリ・OS には伝播しません（Windows キー単体によるスタートメニュー
  起動などの誤動作を防ぐため）。他アプリにも通常通り伝播させたい場合は
  `-pass-through` オプションを付けて起動してください。
- 日本語をほぼ入力しない場所にフォーカスが移ると、IME を自動で OFF に
  します。対象は Windows Terminal(WSL のシェルなど)と、Chrome の
  アドレスバー(マウスでクリックした場合も含む)です。OFF にするのは
  フォーカスが移った瞬間だけなので、その後で `Ctrl + 右Win` で ON に
  すれば日本語を入力できます。不要なら `-auto-off=false` で無効にできます。
- 既定では起動するとバックグラウンドへ回り、起動元のターミナルを閉じても
  常駐し続けます。ターミナルに繋いだまま動かしたいときは `-foreground` を
  付けてください。
- タスクトレイ(通知領域)にアイコンが常駐します。右クリックメニューから
  `Show pressed keys`(押したキーの表示 = デバッグログの ON/OFF)と `Exit`
  (終了)を選べます。
- 既定では何もログ出力しません（Windows 起動時に常駐させる用途を想定した
  静音動作）。`-debug` を付けると、押したキー(`A`, `Ctrl+C`,
  `Alt+Shift+F5` など)と IME ホットキーの発火をコンソールへログ出力します
  (この場合はログの出力先が必要なのでバックグラウンドへは回りません)。
- `-startup` オプションで、Windows ログイン時にこのツールが自動起動する
  ように登録できます。`-uninstall` オプションで登録を解除できます。
- 実行ファイルにアイコンとバージョン情報(製品名 "Win-Win IME" など)を
  埋め込んでいるため、Windows の「設定 > アプリ > スタートアップ」や
  タスクマネージャーのスタートアップ タブに、レジストリパスではなく
  アイコンと製品名で表示されます。

## 動作要件

- Windows 10/11 (amd64)
- ビルドには Go 1.21 以降（WSL / Linux / macOS からのクロスコンパイルで OK）

## ビルド

[Task](https://taskfile.dev/) を使います。アイコン・バージョン情報の埋め込みに
[go-winres](https://github.com/tc-hib/go-winres) を使うため、事前にインストールしてください。

```sh
go install github.com/tc-hib/go-winres@latest
```

```sh
task build
```

`win-win-ime.exe` が生成されます。WSL から Windows のファイルシステムへコピーして実行してください。

```sh
cp win-win-ime.exe /mnt/c/Users/<you>/Desktop/
```

## インストール(スタートアップ登録)

`-startup` で自動起動させる場合は、**`win-win-ime.exe` を必ず
`%LOCALAPPDATA%\win-win-ime\win-win-ime.exe`
(WSL からは `/mnt/c/Users/<you>/AppData/Local/win-win-ime/win-win-ime.exe`)に
配置してから実行してください。** WSL 側のパス(`/home/...`)のまま `-startup`
すると、Windows からはネットワークドライブ上のファイル扱いになり、
アイコン埋め込み済みでも「設定 > アプリ > スタートアップ」がアイコン・
アプリ名の代わりに「レジストリの場所: ...」という表示にフォールバックして
しまいます。

```sh
# WSL 側: ビルドしてから %LOCALAPPDATA%\win-win-ime へコピーする
task install
```

`task install` は `task build` を実行したうえで、WSL 経由の Windows
インタロップ(`cmd.exe`)でその時ログインしている Windows ユーザーの
`%USERPROFILE%` を自動取得し、`%LOCALAPPDATA%\win-win-ime\win-win-ime.exe`
へコピーします(ユーザー名を決め打ちしていないので誰の環境でもそのまま
使えます)。コピーの前に、動いている win-win-ime を `taskkill /F` で
止めます(Windows は実行中の exe を上書きできないため)。コピー後は
自動では起動し直さないので、自分で起動してください。
手動でコピーする場合は、先に win-win-ime を止めてから次のようにしてください:

```sh
mkdir -p "/mnt/c/Users/<you>/AppData/Local/win-win-ime"
cp win-win-ime.exe "/mnt/c/Users/<you>/AppData/Local/win-win-ime/win-win-ime.exe"
```

```powershell
# Windows 側で、コピーした場所から実行する
C:\Users\<you>\AppData\Local\win-win-ime\win-win-ime.exe -startup
```

コードを変更するたびに `task install` を実行し忘れないようにしてください。
登録を解除するときも同じコピー先の実行ファイルから `-uninstall` してください
(レジストリに書き込まれるのはこのパスなので)。

## 実行

Windows 側の PowerShell / コマンドプロンプトから:

```powershell
.\win-win-ime.exe
```

起動すると自分自身をコンソールから切り離した状態で起動し直し、元のプロセスは
すぐ終了します。そのため起動元のターミナル(PowerShell / WSL のシェルなど)を
閉じても常駐し続けます。`Ctrl + 左Win` / `Ctrl + 右Win` を押すと、フォーカスの
あるウィンドウの日本語 IME が OFF / ON に切り替わります。

常駐中はタスクトレイ(通知領域)にアイコンが出ます。終了はトレイアイコンの
右クリックメニューから `Exit` を選んでください。コマンドラインから終了する
場合は、起動時に表示される PID を指定します:

```powershell
taskkill /F /PID 1234
```

バックグラウンドのプロセスはウィンドウもコンソールも持たないため、
`taskkill` には `/F` が必須です。

### タスクトレイのメニュー

トレイアイコンを右クリックすると次の 2 つを選べます。

- `Show pressed keys` — 押したキーのログ表示を ON / OFF します。ON にすると
  ログウィンドウが開き、`A` / `Ctrl+C` / `Alt+Shift+F5` といった
  押したキーと、IME ホットキーの発火(`[win-win-ime] IME OFF` /
  `[win-win-ime] IME ON`)、フォーカスの移動(`[focus] ...`)が表示されます
  (メニューにはチェックマークで現在の状態が出ます)。ログウィンドウを
  閉じるか、メニューでもう一度選ぶと、ログ表示は OFF になります。
  ログウィンドウを閉じても win-win-ime 本体は動き続けます。
- `Exit` — win-win-ime を終了します。

`-debug` を付けて起動した場合は、最初からログ表示が ON の状態になります
(出力先は起動元のターミナルです)。

### オプション

```powershell
.\win-win-ime.exe -foreground
```

`-foreground` を付けると、バックグラウンドへ回らずそのターミナルに
留まります。終了するには `Ctrl+C` を押すか、そのウィンドウを閉じてください
(ウィンドウを閉じると一緒に終了します)。

```powershell
.\win-win-ime.exe -debug
```

`-debug` を付けると、押したキー(`A`, `Ctrl+C`, `Alt+Shift+F5` など)と
`[win-win-ime] IME OFF` / `[win-win-ime] IME ON` のホットキー発火ログが
コンソールに出力されます。ログの出力先が必要なので、`-debug` 指定時は
`-foreground` と同じくバックグラウンドへは回りません。

```powershell
.\win-win-ime.exe -auto-off=false
```

`-auto-off=false` を付けると、Windows Terminal や Chrome のアドレスバーに
フォーカスが移ったときに IME を自動で OFF にする動作を無効にします。
Chrome のアドレスバーは、Windows のアクセシビリティ情報で得られる名前
(`アドレス検索バー` / `Address and search bar`)で判定しています。
Chrome の表示言語がこの 2 つ以外だと、Chrome 側の自動 OFF は効きません。
`-debug` を付けると、フォーカスが移るたびに `[focus] exe=... name=...` の
行が出力されるので、判定に使う値を確認できます。

```powershell
.\win-win-ime.exe -pass-through
```

`-pass-through` を付けると、IME ホットキーのキー入力を他アプリ・OS にも
通常通り伝播させます（既定ではブロックされます）。

```powershell
.\win-win-ime.exe -prefix shift
```

`-prefix` で、IME ホットキーの修飾キーを `shift` / `ctrl`(既定) / `alt` から
選べます。例えば `-prefix shift` なら `Shift + 左Win` で IME OFF、
`Shift + 右Win` で IME ON になります。

```powershell
.\win-win-ime.exe -startup
```

`-startup` を付けて一度実行すると、`HKEY_CURRENT_USER\Software\Microsoft\
Windows\CurrentVersion\Run` にこの実行ファイルのパスを登録し(管理者権限は
不要)、そのまま監視を開始します。以降は Windows へのログインのたびに
`win-win-ime.exe` が自動起動します。登録されるのは実行した時点の実行ファイルの
パスそのものなので、必ず前述の「インストール」節の場所に置いてから
実行してください。

`-startup` と同時に指定した他のオプション(`-prefix` / `-pass-through` /
`-debug` / `-foreground`)も登録コマンドに引き継がれ、以降の自動起動時にも同じ設定で
起動します。例えば `Shift` を使いたい場合は、次のように毎回セットで
指定してください:

```powershell
.\win-win-ime.exe -startup -prefix=shift
```

逆に `-startup` だけを付けて実行すると(既存の登録があっても)そのときの
オプションだけで上書き登録されるため、以前 `-prefix=shift` で登録して
いても既定の `ctrl` に戻ります。設定を変えたいときは、`-startup` を
必要なオプションと一緒に実行し直してください。

```powershell
.\win-win-ime.exe -uninstall
```

`-uninstall` を付けて実行すると、`-startup` で登録したレジストリの値を
削除して終了します(監視は開始しません)。未登録の場合は何もせず終了します。

`-debug` / `-pass-through` / `-prefix` / `-auto-off` / `-foreground` /
`-startup` は組み合わせて指定できます
(例: `.\win-win-ime.exe -startup -prefix shift -debug`)。`-uninstall` は他の
オプションと組み合わせても常に削除のみ行って終了します。

## 注意点

- グローバルキーボードフックはキーロガーと同じ技術です。ウイルス対策ソフトが
  警告を出すことがあります（想定どおりの動作です）。自分の PC でのみ、
  自分が同意した用途（デモ録画・デバッグなど）で使ってください。
- 対象アプリが管理者権限で実行されている場合、フック側も管理者権限で
  実行しないとキーを拾えません。
- `-debug` 指定時、キーを押している間は OS のオートリピートに従って
  `WM_KEYDOWN` が連続発火するため、長押し時はログも連続して出力されます。
- IME 切り替えはフォーカスのあるウィンドウの IME ウィンドウに
  `WM_IME_CONTROL` を送る方式です。IME に対応しないアプリでは何も
  起きない場合があります。
- IME ホットキー(既定で `Ctrl + 左Win` / `Ctrl + 右Win`。`-prefix` で
  変更可能)は既定でこの win-win-ime がキー入力を握りつぶすため、他アプリや
  スタートメニューには渡りません。通常通り渡したい場合は `-pass-through`
  を使ってください。
- `-startup` / `-uninstall` は現在のユーザーの `HKCU` レジストリのみを
  変更します。管理者権限は不要です。
- トレイアイコンは、エクスプローラーが再起動しても自動的に出し直します
  (`TaskbarCreated` ブロードキャストを拾っています)。Windows の設定で
  通知領域のアイコンが隠れている場合は、タスクバーの「^」の中にあります。

## テスト

Windows 依存部分（`syscall` 経由の Win32 API 呼び出し）を除いた純粋ロジック
（`win-win-ime.go`）はどの OS からでもテストできます。

```sh
task test
```

## 開発タスク

```sh
task          # fmt -> vet -> test -> build を通しで実行
task fmt      # gofmt
task vet      # GOOS=windows での go vet
task test     # go test ./...
task winres   # winres/ からアイコン・バージョン情報の .syso を生成(build の依存タスク)
task build    # win-win-ime.exe の生成
task install  # build のうえ %LOCALAPPDATA%\win-win-ime へコピー(-startup 前提)
task start    # install したものを(再)起動。フラグは -- の後に: task start -- -debug
task clean    # 生成物の削除
```

## 実装メモ

- `main.go`: `//go:build windows` タグ付き。`user32.dll` / `kernel32.dll` /
  `imm32.dll` / `advapi32.dll` を `syscall.NewLazyDLL` 経由で呼び、低レベル
  キーボードフックのメッセージループを回す。IME 切り替えは
  `ImmGetDefaultIMEWnd` + `WM_IME_CONTROL` でフォーカス中のウィンドウに
  対して行う。`-startup` は `RegCreateKeyExW` / `RegSetValueExW` で
  `HKCU\...\Run` に自身の実行ファイルパスを書き込み(`registerStartup`)、
  `-uninstall` は `RegDeleteKeyValueW` でその値を削除する
  (`unregisterStartup`)。既定のバックグラウンド常駐は `relaunchDetached`
  が担当し、`DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP` で自分自身を
  起動し直して親は即終了する(コンソールを共有したままだとターミナルを
  閉じたときに一緒に殺されるため)。子は環境変数 `WIN_WIN_IME_DETACHED`
  で自分が起動し直された側だと判断する。外部依存なし（標準ライブラリのみ）。
  `-pass-through` / `-debug` / `-prefix` / `-auto-off` / `-foreground` / `-startup` /
  `-uninstall` フラグは `flag` パッケージで処理。
- `tray.go`: `//go:build windows` タグ付き。通知領域アイコン
  (`Shell_NotifyIconW`)と、その右クリックメニュー(`TrackPopupMenu`)を
  担当する。メッセージ受け取り用に非表示ウィンドウを 1 つ作る
  (`Shell_NotifyIcon` も `TrackPopupMenu` も HWND を要求するため)。
  エクスプローラー再起動時の
  `TaskbarCreated` ブロードキャストを受けてアイコンを再登録する。
- `logwindow.go`: `//go:build windows` タグ付き。`Show pressed keys` で
  開くログウィンドウ(EDIT コントロール 1 つ)。コンソールを使わないのは、
  コンソールを閉じると、それに接続しているプロセス(win-win-ime 本体)も
  終了するため。ログ出力はすべて `logLine` を通り、`-debug` なら標準出力へ、
  ログウィンドウが開いていればそこへ書く。
- `win-win-ime.go`: OS 非依存の純粋ロジック（キー名の lParam 組み立て、
  修飾キー付き文字列のフォーマット、IME ホットキー判定 `imeHotkeyAction`
  とログ整形 `formatIMEActionLog`、`-prefix` の値をパースする
  `parseHotkeyPrefix`、トレイのツールチップ文字列 `formatTrayTooltip`、
  VK コード定数）。ここだけは Linux/macOS でもテスト・実行できる。
- `winres/winres.json` + `winres/icon-*.png`: [go-winres](https://github.com/tc-hib/go-winres)
  用の設定とアイコン画像(Windows ロゴを英字の "A" と「あ」で分けた、IME
  切り替えを表すデザイン。背景は透過済み)。`task winres` が読み込み、
  アイコンと製品名などのバージョン情報を含む
  `rsrc_windows_amd64.syso` を生成する。この `.syso` は `go build` 実行時に
  自動的にリンクされ、`-startup` で登録した際に Windows の設定・タスク
  マネージャーのスタートアップ一覧でアイコン・製品名が表示されるようになる
  (でないとレジストリパスがそのまま表示される)。生成物なのでコミットしない
  (`.gitignore` 対象)。
