# sayuw-ime

![sayuw-ime](sayuw-ime.png)

`Ctrl + 左 Win` で日本語 IME を OFF、`Ctrl + 右 Win` で ON にする Windows 常駐ツールです。

キーは設定で変えられるので、右 Win キーのないノート PC では、例えば「左 Alt 単独で OFF、右 Alt 単独で ON」にできます。

また、日本語をほとんど入力しない次の場所にフォーカスが移ると、IME を自動で OFF にします(対象は設定で変えられます)。

- ターミナル(Windows Terminal、コマンドプロンプトなど)。ほかのアプリから切り替えたときだけで、
  同じターミナルのウィンドウやタブの間で切り替えたときは OFF にしません。
- Chrome のアドレスバー(マウスでクリックした場合も含む)

OFF にするのはフォーカスが移った瞬間だけなので、そのあと `Ctrl + 右Win` で ON にすれば日本語を入力できます。

名前は「左右(さゆう)の W(Win キー)」から来ています。

## 必要なもの

- Windows 10/11 (amd64。Intel / AMD の 64 ビット PC)
- WSL(ビルドとインストールは WSL から行います)
- WSL の中に、Go 1.26.2 以降、[Task](https://taskfile.dev/)、[go-winres](https://github.com/tc-hib/go-winres)

go-winres は次のコマンドで入ります。
入る場所(`$(go env GOPATH)/bin`)に PATH が通っていないと `task deploy` が失敗するので、通しておいてください。

```sh
go install github.com/tc-hib/go-winres@latest
```

## インストール

WSL で、リポジトリを取得して、そのフォルダーで次を実行します。

```sh
git clone https://github.com/oooooooo/sayuw-ime.git
cd sayuw-ime
task deploy    # ビルドして %LOCALAPPDATA%\sayuw-ime にコピーし、起動する
```

`task deploy` は、動いている sayuw-ime を先に止めます。
コードを更新したときも、`task deploy` を実行してください。
コピーだけ(`task install`)、起動だけ(`task start`)を個別に実行することもできます。
sayuw-ime が動いているときにもう一度起動すると、2 つ目は起動せず、動いている sayuw-ime の設定画面が開きます。

Windows へのログイン時に自動で起動させるには、トレイアイコンの右クリックメニューの `設定...` で
`Windows へのログイン時に起動する` をオンにします。

> 自動起動の登録は、`%LOCALAPPDATA%\sayuw-ime` にコピーした exe(`task deploy` で起動したもの)で行ってください。
> WSL 側のパスの exe で登録すると、Windows の「スタートアップ アプリ」一覧にアイコンとアプリ名が表示されません。

### win-win-ime からの移行

旧名 win-win-ime で使っていた場合は、インストールの前に PowerShell で旧版を止め、自動起動の登録と設定を消してください。

```powershell
taskkill /F /IM win-win-ime.exe
& "$env:LOCALAPPDATA\win-win-ime\win-win-ime.exe" -uninstall
Remove-Item -Recurse "$env:LOCALAPPDATA\win-win-ime"
Remove-Item -Recurse "HKCU:\Software\win-win-ime" -ErrorAction SilentlyContinue
```

旧版が動いていなければ、1 行目は「プロセスが見つかりません」というエラーになりますが、無視してかまいません。
旧版の exe を別の場所に置いていた場合は、2 行目をその exe のパスに変えてください。
設定は引き継がれないので、新しい版の `設定...` で設定し直してください。

## 使い方

| 操作 | 動作 |
| --- | --- |
| `Ctrl` を押しながら `左Win` を押して離す | IME を OFF |
| `Ctrl` を押しながら `右Win` を押して離す | IME を ON |
| ターミナル / Chrome のアドレスバーにフォーカス | IME を自動で OFF |

ホットキーは、キーを離した時点で判定します。
途中でほかのキーやマウスのボタンを押すと、IME は切り替えず、Windows のショートカットとしてそのまま通します。
そのため `Ctrl + Win + ←/→`(仮想デスクトップの切り替え)なども、これまでどおり使えます。

起動するとバックグラウンドで常駐し、タスクトレイに「あa」のアイコンが出ます。
アイコンの右クリックメニューでは次を選べます。

- `設定...`: 設定画面を開きます(下記)。
- `押したキーを表示`: 押したキー、IME の切り替え、フォーカスの移動をログウィンドウに表示します。
  ログウィンドウを閉じるとログ表示が止まります(sayuw-ime は動き続けます)。
- `終了`: sayuw-ime を終了します。

メニューと設定画面は、Windows の表示言語が英語なら英語、それ以外なら日本語で表示します。
設定画面とログウィンドウのタイトルには、動いている sayuw-ime のバージョンが出ます。

アイコンが見当たらないときは、タスクバー右下の `^` の中を探してください。

## 設定

`設定...` で次を設定できます。`OK` を押すとすぐに反映され、次回以降の起動にも引き継がれます。

| 項目 | 内容 |
| --- | --- |
| 修飾キー | `Ctrl`(既定) / `Shift` / `Alt` / `なし`(キー単独) |
| IME オフのキー / IME オンのキー | OFF と ON のキー(既定: 左 Win / 右 Win) |
| 下のターミナルやアドレスバーでは ... | フォーカスによる自動 OFF(既定: オン) |
| ターミナル | 自動 OFF の対象にするターミナルの exe 名 |
| アドレスバー | 自動 OFF の対象にするアドレスバー(`exe 名: アクセシビリティ上の名前`) |
| Windows へのログイン時に起動する | Windows ログイン時に自動で起動する |

アドレスバーの名前はブラウザーの表示言語で変わります。
Chrome の日本語・英語以外の表示言語や、Edge などのほかのブラウザーで使うには、
`アドレスバー` の横の `押したキーを表示...` ボタン(トレイのメニューの `押したキーを表示` と同じ)でログウィンドウを開いてからアドレスバーをクリックし、
ログの `[focus] exe=... name=...` の値を `アドレスバー` に 1 行で追加してください。
例えばログが `[focus] exe="msedge.exe" class="..." role="..." name="アドレスと検索バー"` なら、
`msedge.exe: アドレスと検索バー` と書きます(引用符は付けても付けなくてもかまいません)。
`ターミナル` には、exe 名(フルパスではなく `mintty.exe` のような名前)を 1 行に 1 つ書きます。

既定のターミナルやアドレスバーの一覧は、一度 `OK` で保存すると、その内容が使われます。
新しい版で既定の一覧に追加された項目は、保存済みの一覧には自動では入りません。

OFF と ON のキーには、左右の Win、左右の Alt、右 Ctrl を選べます。

JIS キーボードなら、Microsoft IME の設定で「無変換キー = IME オフ、変換キー = IME オン」にもできます。

## コマンドライン引数

`task start -- -prefix shift` のように、`--` の後に付けて指定します。
`task deploy -- -prefix shift` のように、`task deploy` にも付けられます。
`task start` と `task deploy` は、動いている sayuw-ime をいったん止めてから起動します。
sayuw-ime が動いているときに exe を直接起動しても、引数は効きません(動いている sayuw-ime の設定画面が開くだけです)。
例外は `-startup` と `-uninstall` の登録処理で、これらは動いている sayuw-ime を止めずに、PowerShell で直接実行できます。

```powershell
$exe = "$env:LOCALAPPDATA\sayuw-ime\sayuw-ime.exe"
Start-Process -Wait $exe -ArgumentList "-uninstall"
```

sayuw-ime.exe はウィンドウを持つアプリとしてビルドしているので、
`& "...\sayuw-ime.exe"` のように実行すると、PowerShell は終了を待たずに次へ進みます。
終了を待つ必要があるときは、`Start-Process -Wait` を使ってください。

`-prefix` などで変えた値は、その回だけのものです。
ただし、その状態で `設定...` の `OK` を押すと、画面に表示されている値(引数で変えた値も含む)が保存されます。

| 引数 | 内容 |
| --- | --- |
| `-prefix ctrl\|shift\|alt\|none` | 修飾キーを、その回だけ変える |
| `-off-key` / `-on-key` | OFF / ON のキー(`lwin` など)を、その回だけ変える |
| `-auto-off=false` | 自動 OFF を、その回だけ止める |
| `-debug` | ログを起動元のターミナルに出す(バックグラウンドへは回らない) |
| `-foreground` | バックグラウンドへ回らず、起動元のターミナルにつないだまま動かす(PowerShell ではプロンプトがすぐ戻る) |
| `-startup` | Windows ログイン時の自動起動に登録し、そのまま起動する |
| `-uninstall` | 自動起動の登録だけを消す(動いている sayuw-ime は止めず、設定も消さない) |
| `-version` | バージョンを表示して終了する |

## 注意

- キーボードフックはキーロガーと同じ仕組みなので、ウイルス対策ソフトが警告することがあります。
  exe にはコード署名をしていないので、ほかの PC にコピーして使うと SmartScreen や Smart App Control が起動を止めることがあります。
- 管理者権限で動いているアプリには、sayuw-ime も管理者権限で動かさないとホットキーが効きません。
  そのようなアプリに切り替えると、トレイアイコンから一度だけ通知します。
  sayuw-ime を管理者権限で動かすときは、exe を管理者だけが書き込めるフォルダー(`C:\Program Files\sayuw-ime` など)に置いてください。
  `%LOCALAPPDATA%` に置いたまま管理者権限で動かすと、同じユーザーで動くほかのプログラムが exe を差し替えて、管理者権限を奪えてしまいます。
- 日本語以外の入力方式(英語配列など)を選んでいるときは、IME ON にしても日本語入力にはなりません。
  sayuw-ime は IME の ON / OFF だけを切り替えます。
- `task deploy` / `task install` / `task start` は WSL から Windows を操作する前提です。
  WSL のない Windows では使えません。
- 設定と自動起動の登録は、現在のユーザーのレジストリ(`HKCU\Software\sayuw-ime` と `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`)に保存します。
  消し方は「アンインストール」を参照してください。

## アンインストール

`-uninstall` は自動起動の登録を消すだけで、動いている sayuw-ime、exe、設定は残ります。
すべて消すには、PowerShell で次を実行します。

```powershell
taskkill /F /IM sayuw-ime.exe
$exe = "$env:LOCALAPPDATA\sayuw-ime\sayuw-ime.exe"
Start-Process -Wait $exe -ArgumentList "-uninstall"
Remove-Item -Recurse "$env:LOCALAPPDATA\sayuw-ime"
Remove-Item -Recurse "HKCU:\Software\sayuw-ime" -ErrorAction SilentlyContinue
```

3 行目は、exe の終了を待ってから次に進むために `Start-Process -Wait` を使っています。
`&` で実行すると待たないので、4 行目で exe を削除できないことがあります。
sayuw-ime が動いていなければ、1 行目のエラーは無視してかまいません。

1〜3 行目は画面の操作でも代えられます。
先に `設定...` で `Windows へのログイン時に起動する` をオフにして `OK` を押し、
そのあとトレイアイコンの `終了` を選んでから、4・5 行目を実行してください。
先に `終了` を選ぶと、設定画面を開けなくなります。

## 開発

```sh
task          # fmt -> vet -> lint -> test -> build
task test     # OS に依存しないロジックのテスト(Linux でも実行できる)
task lint     # golangci-lint(すべての linter を有効にした設定。.golangci.yml)
task smoke    # Windows 上でのテスト(WSL から実行。画面の外でウィンドウを開き、画像を smoke-out/ に保存)
task build    # sayuw-ime.exe を生成する
task clean    # 生成物を削除する
```

開発の規約は [AGENTS.md](AGENTS.md)、
設計の詳細は [docs/architecture.md](docs/architecture.md) を参照してください。
