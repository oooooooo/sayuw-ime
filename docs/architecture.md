# 設計

ファイルごとの設計と、そう設計した理由をまとめた文書です。
作業の規約は [AGENTS.md](../AGENTS.md) にあります。
ファイルを変更する前に、ここでそのファイルの節を読んでください。

## ビルドとツール

`task build` は `-H=windowsgui` を付けてリンクします。
コンソールアプリとしてビルドすると、ログイン時に起動したときにコンソール窓が一瞬開くためです。
出力が必要なとき、exe は起動元のターミナルのコンソールに自分で接続します(`attachParentConsole`)。
起動元が標準入出力のハンドルを渡している場合(WSL インタロップのパイプなど)は、そのハンドルを使います。

`task install` の `INSTALL_DIR` は、WSL インタロップ経由で PowerShell に `$env:LOCALAPPDATA` を UTF-8 で出力させ、それを `wslpath -u` で変換して求めます。
`$USER` と `$HOME` は WSL 側のユーザーを指していて、Windows 側のユーザーとは限りません。
また、`cmd.exe /c echo` はコンソールのコードページ(CP932)で出力するので、ユーザー名に日本語が含まれると文字化けします。
`task install` と `task start` は、どちらも最初に `taskkill.exe /F` で動いている sayuw-ime を止めます。
Windows は実行中の exe を `cp` で上書きさせず、また、起動し直したときに 2 つのインスタンスが残ってはいけないためです。

exe に埋め込んだアイコンとバージョン情報(`winres/`)によって、Windows のスタートアップの一覧に「Sayuw IME」とアイコンが表示されます。
ただし、表示されるのは、登録した exe が Windows 側のパスにある場合だけです。
自動起動の登録は、`os.Executable()` が返すパスをそのまま書き込みます。
WSL のファイルシステム上のパスはネットワーク上の場所として扱われ、設定アプリには「レジストリの場所: ...」と表示されます。
そのため、自動起動は、`task install` が `%LOCALAPPDATA%\sayuw-ime` に置いたコピーからだけ登録します。

`task build` と `task winres` には、PATH の通った [go-winres](https://github.com/tc-hib/go-winres) が必要です(`go install github.com/tc-hib/go-winres@latest`)。
ビルドのときだけ使うツールなので、モジュールの依存には含めていません。

テストを 1 つだけ実行するには、`go test ./... -run TestHotkeyMachine -v` のようにします。

`go run` で実行するタスクはありません。
ビルドタグ付きのファイルは Windows 専用なので、Windows 以外の GOOS ではビルドも vet もできません。
対応するのは windows/amd64 だけです。
COM の呼び出しや構造体の配置が x64 の ABI を前提にしているので、`unsupported_arch.go` がそれ以外のビルドをわざと失敗させます。

`go vet` は、OS が管理する(GC の対象外の)メモリを読む箇所(フックの `KBDLLHOOKSTRUCT`、COM の vtable、BSTR)で、`possible misuse of unsafe.Pointer` を報告します。
これらは誤検知なので、`task vet` は `-unsafeptr=false` を付けています。
golangci-lint(`task lint`)は、すべての linter を有効にしたうえで、このコードの性質に合わないものだけを無効にしています(理由は `.golangci.yml` のコメントにあります)。
例えば、Win32 の `proc.Call` は errcheck の対象外にしています。このコードは、失敗によって動作が変わる箇所でだけ、戻り値を確認しているためです。
Windows 専用のファイルを含めて検査するため、`GOOS=windows` で実行します。

## スレッド

ロジックの大半を Windows なしでテストできるように、モジュールをビルドタグで分けています。
Win32 へのアクセスは、すべて `syscall.NewLazyDLL` 経由です(cgo も外部の依存もありません)。

**フックのスレッド**(`hook.go`)では、低レベルのキーボードフックとマウスフックだけを動かします。
それ以外(ウィンドウ、フォーカスの WinEvent フック、COM、他のアプリへの IME の要求)は、すべて**メインスレッド**で動かします。
メインスレッドは、`main` の先頭で `runtime.LockOSThread` によって OS スレッドに固定しています。
ウィンドウと、プロセス外の WinEvent フックのメッセージは、作ったスレッドでしか処理されないためです。

スレッドを分けた理由は、Windows がセッション内のすべてのキー入力を、低レベルフックの処理が終わるまで待たせるためです。
さらに Windows は、`LowLevelHooksTimeout`(最大 1 秒)を超えたフックを黙って外します。
IME への要求(他のアプリへの `SendMessageTimeout`)と MSAA の問い合わせは、相手のアプリが遅いと待たされるので、フックのスレッドで動かしてはいけません。

フックのスレッドは、最新の IME の要求を `latestRequest`(アトミックなポインタ)でメインスレッドに渡します。
新しい要求は、まだ処理されていない古い要求を上書きします。キューに並んだり、捨てられたりはしません。
キーのログは、捨てられてもよい `hookLogs` チャネルで渡します。
そして、トレイのウィンドウに `wmHookEvent` を送って、メインスレッドを起こします。
スレッドをまたいで共有するほかの状態は、次の 3 つです。

- `activeBindings`(`atomic.Pointer[bindings]`。`applySettings` が書き込みます)
- `logKeys`(`atomic.Bool`。`syncLogKeys` が `logging()` と同期させます)
- `resetHook`(デスクトップが切り替わったときにセットします)

## ファイル

### `main.go`(`//go:build windows`)

引数の処理と、プロセスの起動・終了を担当します。

- **通常の起動(`startInBackground`):** `os.Executable()` を `DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP` で起動し直します。
  起動元のターミナルとコンソールを共有したプロセスは、ターミナルと一緒に終了してしまうためです。
  起動し直した子プロセスは、環境変数 `SAYUW_IME_DETACHED` で自分が子だと判断し、さらに起動し直すのを防ぎます。
  親プロセスは、子が 2 つの名前付きイベント(`SAYUW_IME_EVENTS` + `-ready` / `-failed`)のどちらかをセットするか、`exitHandedOff` で終了するまで、最大 10 秒待ちます。
  こうして、起動に失敗した子を見失わずに報告します。
  使える標準出力がない場合(`haveOutput`。子プロセスや、エクスプローラーやログイン時の起動)、`fatalf` はメッセージボックスを出します。
  メッセージボックスは閉じるまで処理を止めるので、先に `-failed` をセットします。
  `visitedFlagArgs` は、その回だけの引数を子プロセスに引き継ぎます。
- **多重起動の防止:** `run` は `Local\sayuw-ime` ミューテックスを持ち続けます。
  2 つ目の起動(`handOff`)は、1 つ目のトレイのウィンドウをクラス名で探し、`AllowSetForegroundWindow(相手の pid)` を呼んでから `wmOpenSettings` を送ります。
  1 つ目はウィンドウを作る前にミューテックスを取るので、ウィンドウが見つからないときは、最大 3 秒探し直します。
  トレイのウィンドウはこのメッセージを UIPI の制限から外している(`ChangeWindowMessageFilterEx`)ので、常駐中の sayuw-ime が管理者権限で動いていても引き継げます。
- **`registerStartup` / `unregisterStartup` / `isStartupRegistered`:** ユーザーごとの `HKCU\...\CurrentVersion\Run` の値を扱います(管理者権限は不要です)。
  登録するのは exe のパスだけで、引数は付けません。
  引数を付けると、ログインのたびに、設定画面で保存した内容を上書きしてしまうためです。
  `runCommand` は、ドキュメントに書かれた上限の 260 文字を超えるコマンドラインを拒否します。
  上限を超えると、Windows はログイン時に黙って起動しないためです。
- **`registerStartupOnFirstRun`:** 自動起動は既定でオンです。ただし、`Run` の値は設定とは別の場所なので、既定値を変えるだけでは登録されません。
  そこで、`%LOCALAPPDATA%\sayuw-ime` の exe が起動したときに、`HKCU\Software\sayuw-ime` のキーがまだなければ、初めての起動とみなして登録し、`FirstRunVersion` の値を書きます。
  一度でも使った利用者にはこのキーがあるので、自動起動をオフにした利用者の選択は変わりません。
  キーを開けなかったとき(アクセス拒否など)は、キーがあるかもしれないので、登録しません(`registryKeyMissing`)。
  アンインストールでキーを消したあとに入れ直すと、もう一度登録します。
  `FirstRunVersion` だけがあるキーでは、`loadSettings` は既定の設定を返します(`Settings` の値がないため)。

### `hook.go`(`//go:build windows`)

フックのスレッドです。

- キーボードフックはキー入力を `hotkeyMachine`(後述)に渡し、キーを押した入力は握りつぶしません。
- 単独で押して離すと効果が出るキー(`needsMask`: Win はスタートメニューを、Alt はメニューバーを開きます)の操作をホットキーとして認識したときは、そのキーを離した入力を握りつぶします。
  代わりに、`vkMask` の押下と解放、続いて同じキーの解放を、`SendInput` で注入します(`injectMaskedRelease`)。
  これで Windows には、キーの組み合わせとして見えます。
- `SendInput` が 3 件すべてを注入できなかったときは、本物のキーを離した入力をそのまま通します。
  代わりの入力なしに握りつぶすと、キーが押されたままになり、そのあとの入力がショートカットとして扱われてしまうためです。
  ほかのキーを離した入力は、入れ替えません。
- 注入した入力には `dwExtraInfo` に `injectedMarker` を付け、フックはそれを素通りさせます。
- 要求には、キーを押した時点の前面ウィンドウを記録します。
  メインスレッド側の `handleHookEvents` は、要求を処理する前にフォーカスが移っていたら、その要求を捨てます。
- マウスフックは、判定中の操作を取り消すだけです(Alt + クリックや Win + ドラッグは、ホットキーの操作ではありません)。
- メインスレッドで受けた `EVENT_SYSTEM_DESKTOPSWITCH` の WinEvent は `resetHook` をセットし、フックは次のイベントの前に状態機械をリセットします。

### `ime.go`(`//go:build windows`)

`setIMEOpenStatus` があります。

- キーボードフォーカスのあるウィンドウの既定の IME ウィンドウ(`ImmGetDefaultIMEWnd`)に、`WM_IME_CONTROL` / `IMC_SETOPENSTATUS` を送ります。
  既定の IME ウィンドウはスレッドごとにあり、フォーカスのあるコントロールが前面のウィンドウとは別のスレッドにある場合もあるので、対象のウィンドウは `GetGUIThreadInfo` で求めます。
- 送ったあとは `IMC_GETOPENSTATUS` で状態を読み直し、ログ用に `imeResult`(アクセス拒否、タイムアウト、無視されたなど)を返します。
- IME ウィンドウを経由する方法が、他のプロセスの IME を操作する手段として、ドキュメントに書かれた方法です。
  他のプロセスの HIMC に `ImmSetOpenStatus` を使う方法は、確実ではありません。
- `SendMessageTimeoutW`(`SMTO_ABORTIFHUNG`、200 ミリ秒)で、応答しないアプリに待たされる時間を制限します。

### `focus.go`(`//go:build windows`)

プロセス外の `SetWinEventHook(EVENT_OBJECT_FOCUS)` です。

- フォーカスが変わるたびに、`autoOffRules.shouldForceIMEOff`(後述)で自動 OFF するかを判定します。
- `logging()` の間は、exe 名・ウィンドウクラス・MSAA の役割と名前をログに出します。
  このログを見て、判定のルールを決めました。利用者が、新しいアドレスバーのルールに使う名前を調べるのにも使います。
- 前面のアプリが管理者権限で動いているときは、1 回の起動につき 1 度だけ、トレイから通知します(`processElevated`。トークンを開けないときも、管理者権限とみなします)。
  Windows は、管理者権限のウィンドウへのキー入力を、管理者権限でないフックに渡さないので、ホットキーが黙って効かなくなるためです。
  この確認は、起動時と、プロセスが変わるたびに行います(`lastFocusPID`。通常のメモ帳と管理者権限のメモ帳は exe 名が同じなので、プロセス ID で比べます)。

注意する点は次のとおりです。

- MSAA の呼び出しの間にもメッセージが処理されるので、古いフォーカスイベントの処理の途中に、新しいイベントが処理されることがあります。
  `focusGen` によって、古いほうの判定は捨てられます。
- ルートウィンドウが前面のウィンドウではないフォーカスイベントは、無視します。
  IME の変換候補ウィンドウ(Copilot Keyboard の `APNGWndCls` など)は、入力先のアプリのプロセスの中にあり、開いたときにフォーカスを通知します。
  これに反応すると、変換の途中で IME がオフになってしまいました。
- `lastFocusExe`(起動時に、前面のウィンドウの値で初期化します)によって、ターミナルのルールは、別の exe からフォーカスが移ってきたときだけ働きます。
- MSAA(`AccessibleObjectFromEvent` と、`comCall` による `IAccessible` の vtable の直接呼び出し)で問い合わせると、Chromium はアクセシビリティツリーを作ります。
  そのため、ログを出していないときは、`focusNeedsAccessible` がアドレスバーのルールに必要と判断した場合にだけ問い合わせます。
  `comCall` には、渡したポインタを有効に保つために、`//go:uintptrescapes` が必要です。
  値渡しの `VARIANT` の引数は、x64 の ABI に従い、16 バイト境界にそろえたコピー(`alignedVariant`)へのポインタとして渡します。

### `settings.go`(`//go:build windows`)

`loadSettings` / `saveSettings` があります。

- すべての設定を、レジストリの `Settings` という 1 つの値に、JSON として保存します。
  変換する `marshalSettings` / `unmarshalSettings` は、Linux でテストできるように `sayuw-ime.go` にあります。
  1 回の書き込みで保存されるので、新旧の値が混ざることはありません。
- `loadLegacySettings` は、以前の「1 つの設定に 1 つの値」の形式を読みます。
- ほかに、`applySettings` / `currentSettings` と、自動起動の登録でも使う `regGetString` / `regSetString` があります。

### `settingswindow.go`(`//go:build windows`)

`設定...` の画面です。

- 標準のコントロール(修飾キーのラジオボタン、キーのコンボボックス、自動 OFF のチェックボックス、ルール一覧の複数行の入力欄、ログイン時の起動のチェックボックス)を、96 DPI のピクセルで配置し、`dpiScale` で拡大します。
  画面は、マウスカーソルのあるモニターの中央に開きます。
- 位置は数値で直接指定しているので、コントロールを 1 つ足すときは、その下のものをすべてずらし、`settingsClientH` も増やす必要があります。
- メッセージループは、この画面に `IsDialogMessageW` を使います(Tab、Enter / Esc)。
- `アドレスバー` の横の `押したキーを表示...` ボタンは、`showLogWindow` でログ画面を開きます。
  トレイのメニューと違い、ログ画面が開いていれば閉じずに前面に出します。利用者がボタンをもう一度押すのは、ログ画面を探すときだからです。
  ログ画面は設定画面とは別のウィンドウのままにして、`[focus]` の行を並べて写せるようにしています。
- 左下の `アンインストール...` ボタンは、`uninstall.go` の `uninstall` を呼びます。
- `OK` を押すと、`settingsFromWindow` でコントロールの値を読みます。
  空の設定から組み立てるので、読み忘れたコントロールがあれば、スモークテストの往復テストで見つかります。
  そのあと、検証、保存、反映の順に行い(保存に失敗したら、何も反映しません)、最後に自動起動を登録または解除します。
  どこかで失敗したら、メッセージボックスを出し、画面は開いたままにします。

### `uninstall.go`(`//go:build windows`)

設定画面の `アンインストール...` の処理です。

- 確認のダイアログ(既定のボタンは `いいえ`)のあと、自動起動の登録を消し、`HKCU\Software\sayuw-ime` を `RegDeleteTreeW` で消して、トレイのウィンドウを閉じて終了します。
  登録か設定の削除に失敗したら、メッセージボックスを出して、動き続けます(利用者がやり直せるように)。
- 動いている exe は自分自身を削除できないので、フォルダーの削除は、非表示の PowerShell(`uninstallCleanupScript`)に任せます。
  PowerShell は、sayuw-ime のプロセスの終了を待ってから、フォルダーを削除します。
- 削除するのは、exe が `%LOCALAPPDATA%\sayuw-ime` にあるときだけです(`installedExeDir`)。
  WSL のリポジトリなど、ほかの場所の exe のフォルダーには、sayuw-ime が置いたのではないファイルがあるためです。
- 引数の `-uninstall` は、今までどおり自動起動の登録だけを消します。

### `tray.go`(`//go:build windows`)

通知領域のアイコン(`Shell_NotifyIconW`)、メニュー、バルーンと、それらのメッセージや `wmHookEvent` / `wmOpenSettings` を受け取る非表示のウィンドウです。

- シェルがアイコンの登録を拒否したときは、`ensureTrayIcon` がタイマーで再試行します。
  ログイン時の起動がエクスプローラーより先になることがあり、エクスプローラーの再起動後の `TaskbarCreated` でも同じことが起きるためです。
  唯一の UI であるアイコンがないと、常駐中の sayuw-ime は、タスクマネージャーからしか終了できません。
- アイコンの左クリックで設定画面を、右クリックでメニューを開きます。
  ダブルクリックは 2 回の左クリックとして届き、2 回目は開いている設定画面を前面に出すだけです。
  左クリックでメニューを開くと、ダブルクリックの 2 回目のクリックがメニューに取られるためです。
- `showTrayBalloon` は、常に警告のアイコンで表示します。
- アイコンは、`winres/winres.json` が付けたグループ名 `APP` で読み込みます。

### `logwindow.go`(`//go:build windows`)

`押したキーを表示` の画面です。

- 読み取り専用の複数行の EDIT が 1 つあり、`maxLogLines` 行までを残します。
- ログの出力は、すべて `logLine` を通ります(`-debug` なら標準出力へ、画面が開いていれば画面へ)。
  ログのためだけの処理をする前には、呼び出し側が `logging()` を確認します。
- `AllocConsole` のコンソールではなく独自のウィンドウにしているのは、コンソールを閉じると、それに接続しているプロセス(フックを持つ sayuw-ime)も終了するためです。
  このウィンドウを閉じても、ログ表示が止まるだけです。

### `sayuw-ime.go`

ビルドタグのない、OS に依存しない純粋ロジックです。どの環境でもビルドとテストができます。

- **`hotkeyMachine`:** ホットキーを「押して離す操作」として認識します。
  指定した修飾キーだけを押した状態でキーを押し、そのあとほかのキーもマウスのボタンも押さずにキーを離したときに、動作が発火します(`modState` は、そのイベントの直前の状態です)。
  離した時点で判定するので、途中までが同じ組み合わせ(仮想デスクトップの Ctrl+Win+矢印、画面の切り取りの Shift+Win+S)は、そのまま Windows に届きます。
  以前の、押した時点で判定する方式は、Win キーを握りつぶして、これらを壊していました。
  自動リピートは「すでに押されているキーの押下」として、時間ではなくイベントで判定します。
  リピートまでの時間は利用者が変えられる(フィルターキー機能では最大 20 秒)ためです。
  デスクトップが切り替わったときの `reset` は、セキュアデスクトップ(UAC、ロック画面)で失われたキーの解放によって、キーが押されたままと扱われるのを防ぎます。
- **`bindings` と `hotkeyKeys`:** 修飾キーと OFF / ON のキー、その検証(`validate`)、選べるキーの一覧、修飾キーとキーの解析と名前です。
  アプリケーションキーのように、キーを離したときに効果が出るキーは、わざと選べるキーに含めていません。
- **`autoOffRules`:**
  - `Terminals`(exe 名): 別の exe からフォーカスが移ってきたときだけ働きます。
    ターミナルは、日本語を入力している間にも、自分でフォーカスイベントを出すためです。
  - `AddressBars`(`exe` と、表示言語ごとのアクセシビリティ上の名前): `ROLE_SYSTEM_TEXT` で、`chromiumPageClass` 以外のときだけ一致します。
    そのため、Web ページからは発火させられず、ページ内のフォーカスには問い合わせもしません。
    Chrome は、アドレスバーにフォーカスが入ったことは通知しますが、ページに移ったことは通知しないので、アドレスバーのルールは一致するイベントのたびに働きます。
- **設定とその他:** `settings` / `defaultSettings` / `applyFlag` / `resolveSettings`(その回の引数を保存済みの設定に重ね、全体を検証します)、`marshalSettings` / `unmarshalSettings`、`unquote`(`[focus]` のログから写したルールの引用符やエスケープを元に戻します)、`runCommand`、表示用の関数(`formatTrayTooltip`、`formatIMEActionLog`、`formatFocusLog`、`formatKeyWithMods`、`buildKeyLParam`)があります。

### `ui_text.go`

GUI に表示するすべての文言(トレイのメニュー、設定画面とログ画面、バルーン、エラーのダイアログ)を、言語ごとに 1 つの `uiText`(`uiTextEN` / `uiTextJA`)にまとめています。

- `uiTextFor` は、Windows の表示言語(`GetUserDefaultUILanguage`。`main` で 1 度だけ読んで `ui` に入れます)が英語なら英語を、それ以外なら日本語を選びます。
  日本語を入力するためのツールなので、既定は日本語です。
- GUI に表示するエラーは型にしてあり(`errSameKey`、`prefixConflictError` など)、`localizeError` でどちらの言語でも表示できます。`Error()` は英語の文を返します。
- ログとコマンドラインの出力は、英語のままです(不具合を調べるためのものだからです)。
- GUI の文言を足すときは、両方の言語に入れ(`TestUITextComplete` が確認します)、長いほうの言語に合わせてコントロールの大きさを決めます。

### `sayuw-ime_test.go`

上記のテストです。`task test` が実行するのは、このファイルです。

### `smoke_windows_test.go`

`task smoke` のテストです。実際の Windows のデスクトップが必要です。次を確かめます。

- 設定の読み込み
- 両方の言語の設定画面: 一覧にあるコントロールの ID がそろっているか、すべてのラベルとコンボボックスの選択肢がコントロールの幅に収まるか。画像を `smoke-out/` に保存します
- 設定画面の往復: コントロールを既定以外の 3 通りの値に設定し、読み出した値と、それを JSON に保存して読み込み直した値を確かめます。
  各項目は、どれかの例でゼロ値と異なり、別の例で既定値と異なります。
  また、画面は別の設定で開くので、読み忘れたコントロールがある実装も、コントロールをまったく読まない実装も、テストを通りません
- 開閉を繰り返しても、GDI / USER オブジェクトが増えないか
- フックの処理時間(1 回のキー入力あたり)
- ログ画面
- フックの導入

ウィンドウは画面の外に、アクティブにせずに開き(`offscreenWindows`)、`PrintWindow(…, 0)` で画像にします。
DWM は、画面の外のウィンドウを描画しないためです。

各テストは `runtime.LockOSThread` を呼び、`t.Run` を使いません。
ウィンドウは作ったスレッドのものなので、goroutine が別のスレッドに移ると、自分のウィンドウへのメッセージの送信で止まってしまうためです。

### `winres/`

`go-winres` の入力です。`winres.json`(アイコンのグループとバージョン情報。例: `ProductName: "Sayuw IME"`)と、解像度ごとの PNG の `icon-*.png` があります。

- go-winres は Go 標準の `image` パッケージで画像を読むので、`.ico` ではなく PNG にしています(`.ico` をそのまま渡すと "image: unknown format" で失敗します)。
- `task winres` が `go-winres make` で `rsrc_windows_amd64.syso` を作り、`go build` はこれを自動でリンクします。
- `.syso` は、`.exe` と同じく git の管理対象外です。
