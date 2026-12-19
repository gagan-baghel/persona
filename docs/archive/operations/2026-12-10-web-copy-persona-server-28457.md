# Web copy that calls the Persona server "hub": Settings, admin console, Computers pages and entry points (2026-12-10, #28457)

A point-in-time record of the web change for #28457: every catalog string it rewords, before and after, in each language it changed. The names follow the glossary in [docs/protocol/i18n.md](../../protocol/i18n.md#glossary): the hub is the Persona server; the admin console is Server admin; the Settings category is Persona server; the add-computer way is Server connects; Linked hubs are Linked servers (zh unchanged: 互联), with a primary server and member servers; the server list says Persona servers, Other servers and Add server. The full name is used for top-level entries, address fields and wherever computers are on the same screen; "server" alone only inside the linked-servers feature and the server list. Chinese 服务端 meaning the hub follows the same names.

Kept as they are: commands and file names people type (`personad hub …`, `hub.json`, `docker compose … hub`), developer-only views (the development backup explorer, developer mode), the hub tag on lines the Persona server writes into an extension's log, Persona Link's own menu item "Let the hub connect" (quoted as it is until Persona Link renames it), the screen-share hint that quotes the iOS app's Settings entry (it changes with the iOS app), and strings in chat, the morning brief, meeting recording and session sharing (a later change). The admin overview's card title was a hard-coded "hub"; it now reads `admin-pages-overview.section_server`.

## Settings

192 keys, 553 values.

| Key | | Before | After |
|---|---|---|---|
| `settings-admission.badge_hub` | en | Hub | Persona server |
|  | zh-Hans | 中枢 | Persona 服务器 |
|  | ja | ハブ | Persona サーバー |
| `settings-admission.conflict_body` | zh-Hans | 在你编辑期间，服务端已保存更新版本的准入配置。请先重新加载最新配置后再提交修改。 | 在你编辑期间，已有更新版本的准入配置被保存。请先重新加载最新配置后再提交修改。 |
| `settings-admission.section_global_footer` | en | Applies to every computer unless overridden below. Leave any field blank to use the built-in default shown as a placeholder. | Applies to every computer unless overridden below. Leave any field blank to use the Persona server's default shown as a placeholder. |
|  | zh-Hans | 对所有电脑生效（若单机有覆盖则以单机为准）。留空将沿用占位符中显示的服务端默认基线。 | 对所有电脑生效（若单机有覆盖则以单机为准）。留空将沿用占位符中显示的 Persona 服务器默认基线。 |
|  | ja | 個別設定がないすべてのコンピューターに適用されます。空欄はプレースホルダーに表示されるサーバー既定値を使います。 | 個別設定がないすべてのコンピューターに適用されます。空欄はプレースホルダーに表示される Persona サーバーの既定値を使います。 |
| `settings-assistantsettings.dictation_hub` | en | Hub transcription | Persona server transcription |
|  | zh-Hans | 服务端语音转写 | Persona 服务器转写 |
|  | ja | Hub で文字起こし | Persona サーバーで文字起こし |
| `settings-assistantsettings.dictation_not_ready` | en | Hub transcription is not ready. Automatic mode will use this device. | Persona server transcription is not ready. Automatic mode will use this device. |
|  | zh-Hans | 服务端语音转写尚未就绪，自动模式将使用本机识别。 | Persona 服务器转写尚未就绪，自动模式将使用本机识别。 |
|  | ja | Hub の文字起こしはまだ利用できません。自動モードではこのデバイスを使います。 | Persona サーバーでの文字起こしはまだ利用できません。自動モードではこのデバイスを使います。 |
| `settings-assistantsettings.dictation_not_ready_hub` | en | Hub transcription is not ready. Choose an available speech service or use this device. | Persona server transcription is not ready. Choose an available speech service or use this device. |
|  | zh-Hans | 服务端语音转写尚未就绪。请选择可用的语音转写服务或使用本机识别。 | Persona 服务器转写尚未就绪。请选择可用的语音转写服务或使用本机识别。 |
|  | ja | Hub の文字起こしはまだ利用できません。利用可能なサービスか、このデバイスを選んでください。 | Persona サーバーでの文字起こしはまだ利用できません。利用可能なサービスか、このデバイスを選んでください。 |
| `settings-assistantsettings.dictation_ready` | en | Hub transcription is ready. | Persona server transcription is ready. |
|  | zh-Hans | 服务端语音转写已就绪。 | Persona 服务器转写已就绪。 |
|  | ja | Hub の文字起こしを利用できます。 | Persona サーバーでの文字起こしを利用できます。 |
| `settings-assistantsettings.meeting_reminders_footer` | en | When Persona transcribes a meeting on the hub, charges continue while it records. With auto-end on, if no one replies to a silence reminder within 10 minutes, Persona stops recording. | When Persona transcribes a meeting on the Persona server, charges continue while it records. With auto-end on, if no one replies to a silence reminder within 10 minutes, Persona stops recording. |
|  | zh-Hans | 使用中枢转写时，录音期间会持续计费。开启后，没人说话提醒发出 10 分钟仍无人回应，Persona 会自动结束录音。 | 使用 Persona 服务器转写时，录音期间会持续计费。开启后，没人说话提醒发出 10 分钟仍无人回应，Persona 会自动结束录音。 |
|  | ja | ハブで文字起こしを行う場合、録音中は料金がかかります。オンにすると、無音の通知に10分間応答がない場合に Persona が録音を終了します。 | Persona サーバーで文字起こしを行う場合、録音中は料金がかかります。オンにすると、無音の通知に10分間応答がない場合に Persona が録音を終了します。 |
| `settings-assistantsettings.memory_dreaming_unconfirmed` | en | The hub did not confirm the memory consolidation setting. Reload before trying again. | The Persona server did not confirm the memory consolidation setting. Reload before trying again. |
|  | zh-Hans | 服务端未能确认偏好记忆整理设置，请重新加载后再试。 | Persona 服务器未能确认偏好记忆整理设置，请重新加载后再试。 |
|  | ja | ハブがメモリ整理の設定を確認できませんでした。再読み込みしてからもう一度お試しください。 | Persona サーバーがメモリ整理の設定を確認できませんでした。再読み込みしてからもう一度お試しください。 |
| `settings-assistantsettings.model_led_bundle_pinned_one` | en | {count} setting is pinned by hub configuration and skipped. | {count} setting is pinned by the Persona server's configuration and skipped. |
| `settings-assistantsettings.model_led_bundle_pinned_other` | en | {count} settings are pinned by hub configuration and skipped. | {count} settings are pinned by the Persona server's configuration and skipped. |
|  | zh-Hans | 有 {count} 项设置已被服务端配置锁定，自动跳过。 | 有 {count} 项设置已被 Persona 服务器配置锁定，自动跳过。 |
|  | ja | {count} 件の設定は Hub 設定で固定されているためスキップしました。 | {count} 件の設定は Persona サーバーの設定で固定されているためスキップしました。 |
| `settings-assistantsettings.relay_unconfirmed` | en | The hub did not confirm the relay preference. | The Persona server did not confirm the relay preference. |
|  | zh-Hans | 服务端未能确认此转发回复设置。 | Persona 服务器未能确认此转发回复设置。 |
|  | ja | Hub が返信の設定を確認できませんでした。 | Persona サーバーが返信の設定を確認できませんでした。 |
| `settings-assistantsettings.stale_todo_unconfirmed` | en | The hub did not confirm the stalled to-do setting. Reload before trying again. | The Persona server did not confirm the stalled to-do setting. Reload before trying again. |
|  | zh-Hans | 服务端未确认停滞待办设置，请重新加载后再试。 | Persona 服务器未确认停滞待办设置，请重新加载后再试。 |
|  | ja | ハブが停滞To-do設定を確認しませんでした。再読み込みしてからもう一度お試しください。 | Persona サーバーが停滞To-do設定を確認しませんでした。再読み込みしてからもう一度お試しください。 |
| `settings-assistantsettings.standing_memory_unconfirmed` | en | The hub did not confirm the new size. Reload before trying again. | The Persona server did not confirm the new size. Reload before trying again. |
|  | zh-Hans | 服务端未确认新的容量，请重新加载后再试。 | Persona 服务器未确认新的容量，请重新加载后再试。 |
|  | ja | ハブが新しい容量を確認できませんでした。再読み込みしてからお試しください。 | Persona サーバーが新しい容量を確認できませんでした。再読み込みしてからお試しください。 |
| `settings-assistantsettings.supervision_digest_unconfirmed` | en | The hub did not confirm the supervision digest setting. Reload before trying again. | The Persona server did not confirm the supervision digest setting. Reload before trying again. |
|  | zh-Hans | 服务端未确认督办合并设置，请重新加载后再试。 | Persona 服务器未确认督办合并设置，请重新加载后再试。 |
|  | ja | ハブが監督通知のまとめ設定を確認できませんでした。再読み込みしてからお試しください。 | Persona サーバーが監督通知のまとめ設定を確認できませんでした。再読み込みしてからお試しください。 |
| `settings-assistantsettings.supervision_triage_unconfirmed` | en | The hub did not confirm this setting. Reload before trying again. | The Persona server did not confirm this setting. Reload before trying again. |
|  | zh-Hans | 服务端未确认这项设置，请重新加载后再试。 | Persona 服务器未确认这项设置，请重新加载后再试。 |
|  | ja | ハブがこの設定を確認できませんでした。再読み込みしてからお試しください。 | Persona サーバーがこの設定を確認できませんでした。再読み込みしてからお試しください。 |
| `settings-assistantsettings.task_lessons_unconfirmed` | en | The hub did not confirm the task lessons setting. Reload before trying again. | The Persona server did not confirm the task lessons setting. Reload before trying again. |
|  | zh-Hans | 服务端未能确认任务经验总结设置，请重新加载后再试。 | Persona 服务器未能确认任务经验总结设置，请重新加载后再试。 |
|  | ja | ハブがタスクからの学習設定を確認できませんでした。再読み込みしてからもう一度お試しください。 | Persona サーバーがタスクからの学習設定を確認できませんでした。再読み込みしてからもう一度お試しください。 |
| `settings-assistantsettings.wait_until_hint` | en | Off by default. An Agent on a supervised task can end its turn while the hub checks a deployment, PR, batch or command result without repeated polling. It resumes on the result or timeout; the supervisor is told on timeout. | Off by default. An Agent on a supervised task can end its turn while the Persona server checks a deployment, PR, batch or command result without repeated polling. It resumes on the result or timeout; the supervisor is told on timeout. |
|  | zh-Hans | 默认关闭。开启后，执行受督办任务的 Agent 可以结束本轮，由 hub 检查部署、PR、批处理或命令结果，避免反复轮询。条件满足或超时后恢复该 Agent；超时同时通知督办。 | 默认关闭。开启后，执行受督办任务的 Agent 可以结束本轮，由 Persona 服务器检查部署、PR、批处理或命令结果，避免反复轮询。条件满足或超时后恢复该 Agent；超时同时通知督办。 |
|  | ja | 初期設定はオフ。監督対象のタスクで作業する Agent がターンを終え、hub がデプロイ、PR、バッチ、コマンド結果を繰り返しのポーリングなしで確認します。条件達成またはタイムアウトで Agent を再開し、タイムアウト時は監督役にも通知します。 | 初期設定はオフ。監督対象のタスクで作業する Agent がターンを終え、Persona サーバーがデプロイ、PR、バッチ、コマンド結果を繰り返しのポーリングなしで確認します。条件達成またはタイムアウトで Agent を再開し、タイムアウト時は監督役にも通知します。 |
| `settings-autocompact.legacy` | en | Some controls are unavailable on this Hub. Update your Hub to change them. | Some controls are unavailable on this Persona server. Update your Persona server to change them. |
|  | zh-Hans | 当前 Hub 有些设置无法修改。升级 Hub 后即可调整。 | 当前 Persona 服务器有些设置无法修改。升级 Persona 服务器后即可调整。 |
|  | ja | このハブでは一部の設定を変更できません。変更するにはハブを更新してください。 | この Persona サーバーでは一部の設定を変更できません。変更するには Persona サーバーを更新してください。 |
| `settings-autocompact.unconfirmed` | en | The Hub did not confirm every change. | The Persona server did not confirm every change. |
|  | zh-Hans | Hub 未确认全部更改。 | Persona 服务器未确认全部更改。 |
|  | ja | ハブですべての変更を確認できませんでした。 | Persona サーバーですべての変更を確認できませんでした。 |
| `settings-autocompact.wrong_assistant` | en | The Hub didn’t confirm the selected assistant. | The Persona server didn’t confirm the selected assistant. |
|  | zh-Hans | Hub 未确认你选择的助手。 | Persona 服务器未确认你选择的助手。 |
|  | ja | ハブで選択したアシスタントを確認できませんでした。 | Persona サーバーで選択したアシスタントを確認できませんでした。 |
| `settings-browser-extension.download_failed` | en | The extension ZIP is unavailable. Try again or update your Persona Hub. | The extension ZIP is unavailable. Try again or update your Persona server. |
|  | zh-Hans | 无法获取扩展 ZIP。请重试，或更新你的 Persona Hub。 | 无法获取扩展 ZIP。请重试，或更新你的 Persona 服务器。 |
|  | ja | 拡張機能の ZIP を取得できません。もう一度試すか、Persona Hub を更新してください。 | 拡張機能の ZIP を取得できません。もう一度試すか、Persona サーバーを更新してください。 |
| `settings-connectdevice.loopback` | en | Only this computer can open this address. To sign in on another device, open the web page at the hub's address first, then make a code there. | Only this computer can open this address. To sign in on another device, open the web page at the Persona server's address first, then make a code there. |
|  | zh-Hans | 当前地址仅限这台电脑访问。如需在其他设备上登录，请先通过 hub 的网络地址打开此页面，再重新生成二维码。 | 当前地址仅限这台电脑访问。如需在其他设备上登录，请先通过 Persona 服务器的网络地址打开此页面，再重新生成二维码。 |
|  | ja | このアドレスはこのコンピューターでしか開けません。ほかのデバイスでログインするには、先に hub のアドレスで Web ページを開き、そこでコードを作成してください。 | このアドレスはこのコンピューターでしか開けません。ほかのデバイスでログインするには、先に Persona サーバーのアドレスで Web ページを開き、そこでコードを作成してください。 |
| `settings-connectors.gmail_not_configured_body` | en | Once an admin adds google.client_id to the assistant's manager.json and restarts the hub, the phone app can sign in with Google (a one-time setup). Until then, add Gmail with an app password. | Once an admin adds google.client_id to the assistant's manager.json and restarts the Persona server, the phone app can sign in with Google (a one-time setup). Until then, add Gmail with an app password. |
|  | zh-Hans | 管理员只需在助手的 manager.json 中配置 google.client_id 并重启 hub（一次性配置），手机端即可使用「使用 Google 账号登录」。在此之前，你可以通过应用专用密码添加 Gmail。 | 管理员只需在助手的 manager.json 中配置 google.client_id 并重启 Persona 服务器（一次性配置），手机端即可使用「使用 Google 账号登录」。在此之前，你可以通过应用专用密码添加 Gmail。 |
|  | ja | 管理者がアシスタントの manager.json に google.client_id を追加してハブを再起動すると、スマートフォンで「Google でログイン」できるようになります（初回のみの設定）。それまではアプリパスワードで追加できます。 | 管理者がアシスタントの manager.json に google.client_id を追加して Persona サーバーを再起動すると、スマートフォンで「Google でログイン」できるようになります（初回のみの設定）。それまではアプリパスワードで追加できます。 |
| `settings-connectors.gmail_not_configured_title` | en | This hub isn't set up for Google sign-in | This Persona server isn't set up for Google sign-in |
|  | zh-Hans | 当前 hub 尚未配置 Google 登录 | 当前 Persona 服务器尚未配置 Google 登录 |
|  | ja | このハブは Google ログインが未設定です | この Persona サーバーは Google ログインが未設定です |
| `settings-connectors.lark_footer` | en | Lark accounts sign in through the Lark gateway on the hub machine. This only shows the connection status. | Lark accounts sign in through the Lark gateway on the computer running the Persona server. This only shows the connection status. |
|  | zh-Hans | 飞书账号需在 hub 所在机器的飞书网关中登录，此处仅显示连接状态。 | 飞书账号需在运行 Persona 服务器的电脑上的飞书网关中登录，此处仅显示连接状态。 |
|  | ja | Lark アカウントはハブのマシンの Lark ゲートウェイ でログインします。ここでは接続状態のみ表示します。 | Lark アカウントは Persona サーバーを動かしているコンピューターの Lark ゲートウェイ でログインします。ここでは接続状態のみ表示します。 |
| `settings-connectors.lark_footer_unconfigured` | en | The hub isn't connected to Lark yet. Run the Lark gateway on the hub machine and add it under lark in the assistant's manager.json (docs/extensions/feishu.md). | The Persona server isn't connected to Lark yet. Run the Lark gateway on the computer running the Persona server and add it under lark in the assistant's manager.json (docs/extensions/feishu.md). |
|  | zh-Hans | 当前 hub 尚未连接飞书。请在 hub 所在机器上运行飞书网关，并在助手的 manager.json 的 lark 字段中完成配置（参见 docs/extensions/feishu.md）。 | 当前 Persona 服务器尚未连接飞书。请在运行 Persona 服务器的电脑上运行飞书网关，并在助手的 manager.json 的 lark 字段中完成配置（参见 docs/extensions/feishu.md）。 |
|  | ja | ハブはまだ Lark に接続されていません。ハブのマシンで Lark ゲートウェイ を実行し、アシスタントの manager.json の lark に設定してください（docs/extensions/feishu.md）。 | Persona サーバーはまだ Lark に接続されていません。Persona サーバーを動かしているコンピューターで Lark ゲートウェイ を実行し、アシスタントの manager.json の lark に設定してください（docs/extensions/feishu.md）。 |
| `settings-connectors.mail_footer` | en | Accounts live on the hub. Passwords are stored encrypted and never sent back. The Inbox, assistant, and AI twin share them. You can also just tell Persona "add my email account." | Accounts live on the Persona server. Passwords are stored encrypted and never sent back. The Inbox, assistant, and AI twin share them. You can also just tell Persona "add my email account." |
|  | zh-Hans | 邮箱账号保存在 hub 上，密码会加密存储且绝不会再次明文返回，并由收件箱、助手和 AI 分身共用。你也可以直接在 Persona 中说「帮我添加邮箱」。 | 邮箱账号保存在 Persona 服务器上，密码会加密存储且绝不会再次明文返回，并由收件箱、助手和 AI 分身共用。你也可以直接在 Persona 中说「帮我添加邮箱」。 |
|  | ja | アカウントはハブに保存され、パスワードは暗号化されて二度と返されません。受信トレイ、アシスタント、AI 分身で共有します。Persona に「メールアカウントを追加して」と頼むこともできます。 | アカウントは Persona サーバーに保存され、パスワードは暗号化されて二度と返されません。受信トレイ、アシスタント、AI 分身で共有します。Persona に「メールアカウントを追加して」と頼むこともできます。 |
| `settings-connectors.outlook_ready` | en | This hub has a client ID for Outlook sign-in | This Persona server has a client ID for Outlook sign-in |
|  | zh-Hans | 当前 hub 已配置用于 Outlook 登录的 client ID | 当前 Persona 服务器已配置用于 Outlook 登录的 client ID |
|  | ja | このハブには Outlook ログイン用のクライアント ID があります | この Persona サーバーには Outlook ログイン用のクライアント ID があります |
| `settings-connectors.outlook_register_intro` | en | Outlook sign-in uses an app you register in Microsoft Entra yourself (free, once; this hub keeps using it). You can enter it here, then sign in on your phone: | Outlook sign-in uses an app you register in Microsoft Entra yourself (free, once; this Persona server keeps using it). You can enter it here, then sign in on your phone: |
|  | zh-Hans | Outlook 登录需要使用你在 Microsoft Entra 中自行注册的应用（免费且仅需注册一次，当前 hub 后续都会复用）。你可以先在此填写配置，再到手机上登录： | Outlook 登录需要使用你在 Microsoft Entra 中自行注册的应用（免费且仅需注册一次，当前 Persona 服务器后续都会复用）。你可以先在此填写配置，再到手机上登录： |
|  | ja | Outlook ログインには、自分で Microsoft Entra に登録したアプリを使います（無料、登録は一度だけ。このハブで使い続けます）。ここで入力してから、スマートフォンでログインできます： | Outlook ログインには、自分で Microsoft Entra に登録したアプリを使います（無料、登録は一度だけ。この Persona サーバーで使い続けます）。ここで入力してから、スマートフォンでログインできます： |
| `settings-extensionmarket.auto_footer_on` | en | When an extension from these marketplaces has a new version, the hub installs it while the extension is idle, and asks you first if it needs more permissions. You can turn this off for each extension on its own page. | When an extension from these marketplaces has a new version, the Persona server installs it while the extension is idle, and asks you first if it needs more permissions. You can turn this off for each extension on its own page. |
|  | zh-Hans | 当通过这些市场安装的扩展发布新版本时，hub 会在扩展空闲时自动完成安装；若新版本申请了更多权限，会先征求你的同意。你也可以在各个扩展的详情页中单独关闭自动升级。 | 当通过这些市场安装的扩展发布新版本时，Persona 服务器会在扩展空闲时自动完成安装；若新版本申请了更多权限，会先征求你的同意。你也可以在各个扩展的详情页中单独关闭自动升级。 |
|  | ja | これらのマーケットからインストールした拡張機能に新しいバージョンが出ると、拡張機能がアイドルのときにハブが自動でインストールします。必要な権限が増える場合は先に確認します。拡張機能ごとに、それぞれのページでオフにすることもできます。 | これらのマーケットからインストールした拡張機能に新しいバージョンが出ると、拡張機能がアイドルのときに Persona サーバーが自動でインストールします。必要な権限が増える場合は先に確認します。拡張機能ごとに、それぞれのページでオフにすることもできます。 |
| `settings-extensionmarket.market_intro` | en | Extensions from the marketplaces this hub has added. See what each one can do before you agree to install it. Packages are checked against the marketplace's sha256. | Extensions from the marketplaces this Persona server has added. See what each one can do before you agree to install it. Packages are checked against the marketplace's sha256. |
|  | zh-Hans | 此处展示当前 hub 已添加市场中的所有扩展。安装前请先确认其所需权限，经你同意后再继续安装；所有扩展包都会按市场提供的 SHA256 进行校验。 | 此处展示当前 Persona 服务器已添加市场中的所有扩展。安装前请先确认其所需权限，经你同意后再继续安装；所有扩展包都会按市场提供的 SHA256 进行校验。 |
|  | ja | このハブに登録されたマーケットの拡張機能です。インストール前にできることを確認し、同意してからインストールします。パッケージはマーケットに記載された sha256 で検証されます。 | この Persona サーバーに登録されたマーケットの拡張機能です。インストール前にできることを確認し、同意してからインストールします。パッケージはマーケットに記載された sha256 で検証されます。 |
| `settings-extensionmarket.markets_intro` | en | The hub reads these marketplaces' indexes (persona-extensions.json). A GitHub marketplace can take a read-only token: private repos need one to be read, and public repos get a higher rate limit so they're less likely to be throttled. The token is stored encrypted on the hub, sent only to that marketplace, and never shown again. git: marketplaces use the hub machine's own SSH credentials. | The Persona server reads these marketplaces' indexes (persona-extensions.json). A GitHub marketplace can take a read-only token: private repos need one to be read, and public repos get a higher rate limit so they're less likely to be throttled. The token is stored encrypted on the Persona server, sent only to that marketplace, and never shown again. git: marketplaces use the SSH credentials of the computer running the Persona server. |
|  | zh-Hans | hub 会读取这些市场的扩展索引（persona-extensions.json）。对于 GitHub 市场，你可以配置只读 token：私有仓库需要配置后才能读取，公开仓库配置后也可获得更高的请求额度，避免触发限流。token 会加密保存在 hub 上，仅发送至对应市场且保存后不再显示。以 git: 开头的市场将使用 hub 机器本地的 SSH 凭据。 | Persona 服务器会读取这些市场的扩展索引（persona-extensions.json）。对于 GitHub 市场，你可以配置只读 token：私有仓库需要配置后才能读取，公开仓库配置后也可获得更高的请求额度，避免触发限流。token 会加密保存在 Persona 服务器上，仅发送至对应市场且保存后不再显示。以 git: 开头的市场将使用运行 Persona 服务器的电脑本地的 SSH 凭据。 |
|  | ja | ハブはこれらのマーケットのインデックス（persona-extensions.json）を読み込みます。GitHub マーケットには読み取り専用のトークンを設定できます。非公開リポジトリはトークンがないと読み込めず、公開リポジトリでもレート制限にかかりにくくなります。トークンは暗号化してハブに保存され、そのマーケットにだけ送信され、設定後は表示されません。git: のマーケットはハブのマシンの SSH 認証情報を使います。 | Persona サーバーはこれらのマーケットのインデックス（persona-extensions.json）を読み込みます。GitHub マーケットには読み取り専用のトークンを設定できます。非公開リポジトリはトークンがないと読み込めず、公開リポジトリでもレート制限にかかりにくくなります。トークンは暗号化して Persona サーバーに保存され、そのマーケットにだけ送信され、設定後は表示されません。git: のマーケットは Persona サーバーを動かしているコンピューターの SSH 認証情報を使います。 |
| `settings-extensionmarket.remove_market_affected_one` | en | The hub stops reading this market. 1 extension installed from it stays, but stops upgrading until the market is added again with the same address. | The Persona server stops reading this market. 1 extension installed from it stays, but stops upgrading until the market is added again with the same address. |
| `settings-extensionmarket.remove_market_affected_other` | en | The hub stops reading this market. {count} extensions installed from it stay, but stop upgrading until the market is added again with the same address. | The Persona server stops reading this market. {count} extensions installed from it stay, but stop upgrading until the market is added again with the same address. |
|  | zh-Hans | hub 将不再读取此市场。此前通过该市场安装的 {count} 个扩展会予以保留，但不再升级，直到你使用相同地址重新添加该市场。 | Persona 服务器将不再读取此市场。此前通过该市场安装的 {count} 个扩展会予以保留，但不再升级，直到你使用相同地址重新添加该市场。 |
|  | ja | ハブはこのマーケットを読まなくなります。そこからインストールした{count}件の拡張機能は残りますが、同じアドレスでマーケットを追加し直すまでアップグレードされません。 | Persona サーバーはこのマーケットを読まなくなります。そこからインストールした{count}件の拡張機能は残りますが、同じアドレスでマーケットを追加し直すまでアップグレードされません。 |
| `settings-extensionmarket.remove_market_note` | en | The hub stops reading this market. Extensions installed from it stay, but stop upgrading until the market is added again with the same address. | The Persona server stops reading this market. Extensions installed from it stay, but stop upgrading until the market is added again with the same address. |
|  | zh-Hans | hub 将不再读取此市场。此前通过该市场安装的扩展会予以保留，但不再升级，直到你使用相同地址重新添加该市场。 | Persona 服务器将不再读取此市场。此前通过该市场安装的扩展会予以保留，但不再升级，直到你使用相同地址重新添加该市场。 |
|  | ja | ハブはこのマーケットを読まなくなります。そこからインストールした拡張機能は残りますが、同じアドレスでマーケットを追加し直すまでアップグレードされません。 | Persona サーバーはこのマーケットを読まなくなります。そこからインストールした拡張機能は残りますが、同じアドレスでマーケットを追加し直すまでアップグレードされません。 |
| `settings-extensionmarket.remove_market_unused` | en | The hub stops reading this market. No installed extension came from it. | The Persona server stops reading this market. No installed extension came from it. |
|  | zh-Hans | hub 将不再读取此市场。当前没有通过该市场安装的扩展。 | Persona 服务器将不再读取此市场。当前没有通过该市场安装的扩展。 |
|  | ja | ハブはこのマーケットを読まなくなります。このマーケットからインストールした拡張機能はありません。 | Persona サーバーはこのマーケットを読まなくなります。このマーケットからインストールした拡張機能はありません。 |
| `settings-extensionmarket.token_hint` | en | For GitHub, use a read-only fine-grained token: for a private repo, give it Contents read access; for a public repo, choose Public repositories with no permissions, which raises the limit from 60 reads an hour to 5,000. It's stored encrypted on the hub and never shown again. | For GitHub, use a read-only fine-grained token: for a private repo, give it Contents read access; for a public repo, choose Public repositories with no permissions, which raises the limit from 60 reads an hour to 5,000. It's stored encrypted on the Persona server and never shown again. |
|  | zh-Hans | 对于 GitHub 市场，请使用只读的 fine-grained token：私有仓库需授予 Contents 只读权限；公开仓库选择 Public repositories 且无需勾选任何权限，即可将读取额度从每小时 60 次提升至 5,000 次。token 会加密保存在 hub 上，保存后不再显示。 | 对于 GitHub 市场，请使用只读的 fine-grained token：私有仓库需授予 Contents 只读权限；公开仓库选择 Public repositories 且无需勾选任何权限，即可将读取额度从每小时 60 次提升至 5,000 次。token 会加密保存在 Persona 服务器上，保存后不再显示。 |
|  | ja | GitHub では読み取り専用の fine-grained token を使います。非公開リポジトリは Contents の読み取り権限を、公開リポジトリは Public repositories を選び権限を付けずに設定すると、1 時間 60 回の上限が 5,000 回になります。ハブに暗号化して保存され、設定後は表示されません。 | GitHub では読み取り専用の fine-grained token を使います。非公開リポジトリは Contents の読み取り権限を、公開リポジトリは Public repositories を選び権限を付けずに設定すると、1 時間 60 回の上限が 5,000 回になります。Persona サーバーに暗号化して保存され、設定後は表示されません。 |
| `settings-extensionmarket.token_hint_git` | en | git: marketplaces are read with the hub machine's own SSH credentials and take no token. | git: marketplaces are read with the SSH credentials of the computer running the Persona server and take no token. |
|  | zh-Hans | git: 类型的市场会使用 hub 机器自身的 SSH 凭据读取，无需配置 token。 | git: 类型的市场会使用运行 Persona 服务器的电脑自身的 SSH 凭据读取，无需配置 token。 |
|  | ja | git: のマーケットはハブのマシンの SSH 認証情報で読み込むため、トークンは使いません。 | git: のマーケットは Persona サーバーを動かしているコンピューターの SSH 認証情報で読み込むため、トークンは使いません。 |
| `settings-extensionmarket.token_reload_note` | en | After saving, the hub reads the index again with it. | After saving, the Persona server reads the index again with it. |
|  | zh-Hans | 保存后，hub 将使用该 token 重新读取市场索引。 | 保存后，Persona 服务器将使用该 token 重新读取市场索引。 |
|  | ja | 保存後、ハブはこのトークンでインデックスを再読み込みします。 | 保存後、Persona サーバーはこのトークンでインデックスを再読み込みします。 |
| `settings-extensions.no_mac` | en | No Macs on this hub yet. | No Macs on this Persona server yet. |
|  | zh-Hans | 当前 hub 尚未连接任何 Mac。 | 当前 Persona 服务器尚未连接任何 Mac。 |
|  | ja | このハブにはまだ Mac がありません。 | この Persona サーバーにはまだ Mac がありません。 |
| `settings-extensions.no_machine` | en | No machines on this hub yet. | No computers on this Persona server yet. |
|  | zh-Hans | 当前 hub 尚未连接任何机器。 | 当前 Persona 服务器尚未连接任何电脑。 |
|  | ja | このハブにはまだマシンがありません。 | この Persona サーバーにはまだコンピューターがありません。 |
| `settings-extensions.sandbox_admin_elsewhere` | en | The admin page only opens on the hub machine, or from a network its admin settings allow. Open the admin page there, then go to Extensions › {name} › Network and isolation. | The admin page only opens on the computer running the Persona server, or from a network its admin settings allow. Open the admin page there, then go to Extensions › {name} › Network and isolation. |
|  | zh-Hans | 管理界面只能在 hub 所在的电脑上，或从其管理设置允许的网络打开。请在那里打开管理界面，进入「扩展 › {name} › 网络与隔离」。 | 管理界面只能在运行 Persona 服务器的电脑上，或从其管理设置允许的网络打开。请在那里打开管理界面，进入「扩展 › {name} › 网络与隔离」。 |
|  | ja | 管理画面は hub のあるコンピュータ、またはその管理設定で許可されたネットワークからのみ開けます。そこで管理画面を開き、「拡張機能 › {name} › ネットワークと分離」へ進んでください。 | 管理画面は Persona サーバーを動かしているコンピューター、またはその管理設定で許可されたネットワークからのみ開けます。そこで管理画面を開き、「拡張機能 › {name} › ネットワークと分離」へ進んでください。 |
| `settings-extensions.schedules_footer` | en | These run on their own on the hub machine. To stop one, switch it off in the list above. | These run on their own on the computer running the Persona server. To stop one, switch it off in the list above. |
|  | zh-Hans | 这些会在 hub 所在的机器上自动运行。要停止某一项，在上方列表中把它关掉。 | 这些会在运行 Persona 服务器的电脑上自动运行。要停止某一项，在上方列表中把它关掉。 |
|  | ja | これらはハブのマシンで自動的に実行されます。止めるには、上の一覧でオフにします。 | これらは Persona サーバーを動かしているコンピューターで自動的に実行されます。止めるには、上の一覧でオフにします。 |
| `settings-extensions.secret_hint` | en | Stored on the hub and given only to this extension. | Stored on the Persona server and given only to this extension. |
|  | zh-Hans | 保存在 hub 上，仅提供给此扩展使用。 | 保存在 Persona 服务器上，仅提供给此扩展使用。 |
|  | ja | ハブに保存され、この拡張機能にだけ渡されます。 | Persona サーバーに保存され、この拡張機能にだけ渡されます。 |
| `settings-extensions.secrets_footer` | en | Secrets are stored encrypted on the hub and given only to this extension. Once saved they're never shown again; you can only replace or clear them. | Secrets are stored encrypted on the Persona server and given only to this extension. Once saved they're never shown again; you can only replace or clear them. |
|  | zh-Hans | 密钥会加密保存在 hub 上，并仅提供给此扩展使用。保存后不再显示原文，只能重新替换或清除。 | 密钥会加密保存在 Persona 服务器上，并仅提供给此扩展使用。保存后不再显示原文，只能重新替换或清除。 |
|  | ja | シークレットはハブに暗号化して保存され、この拡張機能にだけ渡されます。保存後は表示されず、置き換えか削除のみできます。 | シークレットは Persona サーバーに暗号化して保存され、この拡張機能にだけ渡されます。保存後は表示されず、置き換えか削除のみできます。 |
| `settings-features.features_hint` | en | Turning a feature off hides it and stops loading it in this browser. Server background work and your data stay intact. | Turning a feature off hides it and stops loading it in this browser. The Persona server's background work and your data stay intact. |
|  | zh-Hans | 关闭后仅在此浏览器隐藏并停止加载，服务端后台任务与数据不受影响。 | 关闭后仅在此浏览器隐藏并停止加载，Persona 服务器的后台任务与数据不受影响。 |
|  | ja | オフにすると、このブラウザで非表示になり読み込まれなくなります。サーバー処理とデータは残ります。 | オフにすると、このブラウザで非表示になり読み込まれなくなります。Persona サーバーの処理とデータは残ります。 |
| `settings-features.features_not_offered` | en | Your hub doesn't offer this feature. | Your Persona server doesn't offer this feature. |
|  | zh-Hans | 当前服务端未提供此功能。 | 当前 Persona 服务器未提供此功能。 |
|  | ja | お使いの hub はこの機能を提供していません。 | お使いの Persona サーバーはこの機能を提供していません。 |
| `settings-feishubot.credentials_managed` | en | These credentials are managed in the hub configuration. | These credentials are managed in the Persona server's configuration. |
|  | zh-Hans | 这些凭证由中枢配置管理。 | 这些凭证由 Persona 服务器配置管理。 |
|  | ja | この認証情報はハブの設定で管理されています。 | この認証情報は Persona サーバーの設定で管理されています。 |
| `settings-feishubot.credentials_secret_note` | en | The App Secret is stored encrypted on the hub and won't be shown again. | The App Secret is stored encrypted on the Persona server and won't be shown again. |
|  | zh-Hans | App Secret 会加密保存在 hub 上，保存后不再显示原文。 | App Secret 会加密保存在 Persona 服务器上，保存后不再显示原文。 |
|  | ja | App Secret はハブに暗号化して保存され、再表示されません。 | App Secret は Persona サーバーに暗号化して保存され、再表示されません。 |
| `settings-feishubot.howto_footer` | en | The hub opens the persistent connection itself, so it doesn't need a public address. | The Persona server opens the persistent connection itself, so it doesn't need a public address. |
|  | zh-Hans | 长连接由 hub 主动发起，因此 hub 无需配置公网地址。 | 长连接由 Persona 服务器主动发起，因此 Persona 服务器无需配置公网地址。 |
|  | ja | 永続接続はハブから接続するため、ハブにパブリックアドレスは不要です。 | 永続接続は Persona サーバーから接続するため、Persona サーバーにパブリックアドレスは不要です。 |
| `settings-hubconnector.device_flow_footer` | en | The device code authorization is stored encrypted on the hub and forgotten when you switch to a computer's gh sign-in. | The device code authorization is stored encrypted on the Persona server and forgotten when you switch to a computer's gh sign-in. |
|  | zh-Hans | 设备码授权凭据会加密保存在 hub 上；切换为电脑上的 gh 登录时，该授权会被清除。 | 设备码授权凭据会加密保存在 Persona 服务器上；切换为电脑上的 gh 登录时，该授权会被清除。 |
|  | ja | デバイスコードの承認情報はハブに暗号化して保存され、コンピューターのghサインインに切り替えると破棄されます。 | デバイスコードの承認情報は Persona サーバーに暗号化して保存され、コンピューターのghサインインに切り替えると破棄されます。 |
| `settings-hubconnector.imessage_delete` | en | Delete messages saved on the hub | Delete messages saved on the Persona server |
|  | zh-Hans | 删除 hub 上已保存的信息 | 删除 Persona 服务器上已保存的信息 |
|  | ja | ハブに保存済みのメッセージを削除 | Persona サーバーに保存済みのメッセージを削除 |
| `settings-hubconnector.imessage_delete_title` | en | Delete messages saved on the hub? | Delete messages saved on the Persona server? |
|  | zh-Hans | 删除 hub 上已保存的信息？ | 删除 Persona 服务器上已保存的信息？ |
|  | ja | ハブに保存済みのメッセージを削除しますか？ | Persona サーバーに保存済みのメッセージを削除しますか？ |
| `settings-hubconnector.not_on_hub` | en | The hub doesn't have this connector | The Persona server doesn't have this connector |
|  | zh-Hans | hub 上没有这个连接器 | Persona 服务器上没有这个连接器 |
|  | ja | このコネクタはハブにありません | このコネクタは Persona サーバーにありません |
| `settings-hubsettings.ahead_of_source` | en | This hub is running a newer version than this source offers. Downgrades aren't supported to protect database and state compatibility. | This Persona server is running a newer version than this source offers. Downgrades aren't supported to protect database and state compatibility. |
|  | zh-Hans | 当前服务端运行的版本高于此更新来源提供的版本。为保护数据库与状态兼容性，不支持降级。 | 当前 Persona 服务器运行的版本高于此更新来源提供的版本。为保护数据库与状态兼容性，不支持降级。 |
|  | ja | このハブは、選択した更新元が提供するバージョンより新しいバージョンで動作しています。データベースと状態の互換性を守るため、ダウングレードには対応していません。 | この Persona サーバーは、選択した更新元が提供するバージョンより新しいバージョンで動作しています。データベースと状態の互換性を守るため、ダウングレードには対応していません。 |
| `settings-hubsettings.ahead_web_dev_body` | en | This hub is running a Web development build that is newer than the latest published release from this source. Downgrades aren't supported to protect database and state compatibility. | This Persona server is running a Web development build that is newer than the latest published release from this source. Downgrades aren't supported to protect database and state compatibility. |
|  | zh-Hans | 当前服务端运行的 Web 开发版高于此来源已发布的最新版本。为保护数据库与状态兼容性，不支持降级。 | 当前 Persona 服务器运行的 Web 开发版高于此来源已发布的最新版本。为保护数据库与状态兼容性，不支持降级。 |
|  | ja | このハブで動作中の Web開発版 は、この更新元の最新公開リリースより新しいバージョンです。データベースと状態の互換性を守るため、ダウングレードには対応していません。 | この Persona サーバーで動作中の Web開発版 は、この更新元の最新公開リリースより新しいバージョンです。データベースと状態の互換性を守るため、ダウングレードには対応していません。 |
| `settings-hubsettings.auto_notice` | en | The hub updates itself when idle. | The Persona server updates itself when idle. |
|  | zh-Hans | 服务端会在空闲时自动更新。 | Persona 服务器会在空闲时自动更新。 |
|  | ja | ハブはアイドル時に自動でアップデートします。 | Persona サーバーはアイドル時に自動でアップデートします。 |
| `settings-hubsettings.auto_update` | en | Update hub automatically | Update Persona server automatically |
|  | zh-Hans | 自动更新服务端 | 自动更新 Persona 服务器 |
|  | ja | ハブを自動アップデート | Persona サーバーを自動アップデート |
| `settings-hubsettings.backup_builtin` | en | The hub pauses its own writers during the snapshot. Remote assistants with their own storage can keep working. | The Persona server pauses its own writers during the snapshot. Remote assistants with their own storage can keep working. |
|  | zh-Hans | 创建快照期间，服务端会暂停自身的写入操作，独立存储数据的远程助手可继续正常工作。 | 创建快照期间，Persona 服务器会暂停自身的写入操作，独立存储数据的远程助手可继续正常工作。 |
|  | ja | スナップショットの作成中はハブが自身の書き込みを一時停止します。別の場所にデータを保存するリモートのアシスタントは作業を続けられます。 | スナップショットの作成中は Persona サーバーが自身の書き込みを一時停止します。別の場所にデータを保存するリモートのアシスタントは作業を続けられます。 |
| `settings-hubsettings.cannot_next_step_config` | en | After configuring a valid update.url in hub.json, restart the hub to enable update checks. | After configuring a valid update.url in hub.json, restart the Persona server to enable update checks. |
|  | zh-Hans | 在 hub.json 中配置有效的 update.url 并重启服务端后，即可启用更新检查。 | 在 hub.json 中配置有效的 update.url 并重启 Persona 服务器后，即可启用更新检查。 |
|  | ja | hub.json に有効な update.url を設定してハブを再起動すると、アップデート確認が有効になります。 | hub.json に有効な update.url を設定して Persona サーバーを再起動すると、アップデート確認が有効になります。 |
| `settings-hubsettings.cannot_next_step_dev` | en | Install an official release build on the hub machine to enable automatic updates. | Install an official release build on the computer running the Persona server to enable automatic updates. |
|  | zh-Hans | 请在服务端所在机器上安装官方发布版本以启用自动更新。 | 请在运行 Persona 服务器的电脑上安装官方发布版本以启用自动更新。 |
|  | ja | 自動アップデートを有効にするには、ハブのマシンに公式リリースをインストールしてください。 | 自動アップデートを有効にするには、Persona サーバーを動かしているコンピューターに公式リリースをインストールしてください。 |
| `settings-hubsettings.cannot_next_step_source_or_switch` | en | Configure a valid update.url in hub.json and restart the hub, or switch back to an available update source above. | Configure a valid update.url in hub.json and restart the Persona server, or switch back to an available update source above. |
|  | zh-Hans | 请在 hub.json 中配置有效的 update.url 并重启服务端，或切回上方可用的更新来源。 | 请在 hub.json 中配置有效的 update.url 并重启 Persona 服务器，或切回上方可用的更新来源。 |
|  | ja | hub.json に有効な update.url を設定してハブを再起動するか、上で利用可能な更新元に戻してください。 | hub.json に有効な update.url を設定して Persona サーバーを再起動するか、上で利用可能な更新元に戻してください。 |
| `settings-hubsettings.cannot_next_step_web_dev` | en | Update hub.json on the hub machine and restart, or switch to Release or Beta above. | Update hub.json on the computer running the Persona server and restart, or switch to Release or Beta above. |
|  | zh-Hans | 请在服务端所在机器上更新 hub.json 并重启，或切换到上方的「发布版」或「Beta（预发布）」。 | 请在运行 Persona 服务器的电脑上更新 hub.json 并重启，或切换到上方的「发布版」或「Beta（预发布）」。 |
|  | ja | ハブのマシンで hub.json を更新して再起動するか、上で「リリース版」または「Beta（プレリリース）」に切り替えてください。 | Persona サーバーを動かしているコンピューターで hub.json を更新して再起動するか、上で「リリース版」または「Beta（プレリリース）」に切り替えてください。 |
| `settings-hubsettings.computer_auto_footer` | en | Off by default. When on, each assistant updates the Persona service on supported computers after the hub confirms the commit. Offline computers can update when they reconnect. | Off by default. When on, each assistant updates the Persona service on supported computers after the Persona server confirms the commit. Offline computers can update when they reconnect. |
|  | zh-Hans | 默认关闭。开启后，在服务端确认提交后，各助手会自动更新受支持电脑上的 Persona 服务；离线电脑将在重新连接后更新。 | 默认关闭。开启后，在 Persona 服务器确认提交后，各助手会自动更新受支持电脑上的 Persona 服务；离线电脑将在重新连接后更新。 |
|  | ja | 初期設定はオフです。オンにすると、ハブがコミットを確認した後、各アシスタントが対応するコンピューターの Persona サービスを更新します。オフラインのコンピューターは再接続時に更新できます。 | 初期設定はオフです。オンにすると、Persona サーバーがコミットを確認した後、各アシスタントが対応するコンピューターの Persona サービスを更新します。オフラインのコンピューターは再接続時に更新できます。 |
| `settings-hubsettings.dev_nodes_footer` | en | Assistants use verified packages from the hub first. If a platform has no package, the assistant needs Git and Go on its own computer to build the confirmed commit. For a manual update, open a computer and choose Redeploy. | Assistants use verified packages from the Persona server first. If a platform has no package, the assistant needs Git and Go on its own computer to build the confirmed commit. For a manual update, open a computer and choose Redeploy. |
|  | zh-Hans | 各助手优先使用服务端提供并已通过校验的软件包。如果缺少对应平台的安装包，助手将需要在所在电脑上使用 Git 和 Go 本地编译已确认的提交。如需手动更新，请打开对应电脑页面并选择「重新部署」。 | 各助手优先使用 Persona 服务器提供并已通过校验的软件包。如果缺少对应平台的安装包，助手将需要在所在电脑上使用 Git 和 Go 本地编译已确认的提交。如需手动更新，请打开对应电脑页面并选择「重新部署」。 |
|  | ja | 各アシスタントは、まずハブが提供する検証済みのパッケージを使います。対応するパッケージがない場合は、アシスタントを実行するコンピューターに Git と Go があれば、確認済みのコミットをビルドできます。手動で更新するには、コンピューターを開いて「再デプロイ」を選んでください。 | 各アシスタントは、まず Persona サーバーが提供する検証済みのパッケージを使います。対応するパッケージがない場合は、アシスタントを実行するコンピューターに Git と Go があれば、確認済みのコミットをビルドできます。手動で更新するには、コンピューターを開いて「再デプロイ」を選んでください。 |
| `settings-hubsettings.dev_scope` | en | The hub builds the web app and services from one commit. Once the hub confirms that commit, independent assistants update when idle. If an assistant fails to start, it restores its previous program. | The Persona server builds the web app and services from one commit. Once the Persona server confirms that commit, independent assistants update when idle. If an assistant fails to start, it restores its previous program. |
|  | zh-Hans | 服务端会基于同一提交编译网页应用及各项服务。服务端确认该提交后，独立助手将在空闲时自动更新；如果新版本启动失败，助手会自动恢复至上一版本。 | Persona 服务器会基于同一提交编译网页应用及各项服务。Persona 服务器确认该提交后，独立助手将在空闲时自动更新；如果新版本启动失败，助手会自动恢复至上一版本。 |
|  | ja | ハブは同じコミットから Web アプリと各サービスをビルドします。ハブがそのコミットを確認すると、独立したアシスタントは待機中に更新します。起動に失敗した場合は、以前のプログラムに戻します。 | Persona サーバーは同じコミットから Web アプリと各サービスをビルドします。Persona サーバーがそのコミットを確認すると、独立したアシスタントは待機中に更新します。起動に失敗した場合は、以前のプログラムに戻します。 |
| `settings-hubsettings.dev_setup` | en | Web development updates need a Linux or macOS hub that starts the built-in assistant. | Web development updates need a Persona server on Linux or macOS that starts the built-in assistant. |
|  | zh-Hans | 开发版更新需要一台运行内置助手的 Linux 或 macOS服务端。 | 开发版更新需要一台在 Linux 或 macOS 上运行、并启动内置助手的 Persona 服务器。 |
|  | ja | 開発版の更新には、内蔵アシスタントを起動するLinux/macOSのhubが必要です。 | 開発版の更新には、内蔵アシスタントを起動するLinux/macOSの Persona サーバーが必要です。 |
| `settings-hubsettings.hub_package` | en | Package from hub | Package from the Persona server |
|  | zh-Hans | 来自服务端的软件包 | 来自 Persona 服务器的软件包 |
|  | ja | ハブのパッケージ | Persona サーバーのパッケージ |
| `settings-hubsettings.sharing_address_hint` | en | Conversation share links use this hub's address by default, or an optional separate address. | Conversation share links use this Persona server's address by default, or an optional separate address. |
|  | zh-Hans | 对话分享链接默认使用这个 hub 自己的地址，也可以按需设置单独的分享地址。 | 对话分享链接默认使用这台 Persona 服务器自己的地址，也可以按需设置单独的分享地址。 |
|  | ja | 会話の共有リンクはデフォルトでこのハブ自身のアドレスを使います。任意で別の共有アドレスも設定できます。 | 会話の共有リンクはデフォルトでこの Persona サーバー自身のアドレスを使います。任意で別の共有アドレスも設定できます。 |
| `settings-hubsettings.sharing_footer_private` | en | Saving applies right away; the hub doesn't restart. | Saving applies right away; the Persona server doesn't restart. |
|  | zh-Hans | 保存后立即生效，hub 不需要重启。 | 保存后立即生效，Persona 服务器不需要重启。 |
|  | ja | 保存するとすぐに反映され、ハブの再起動は不要です。 | 保存するとすぐに反映され、Persona サーバーの再起動は不要です。 |
| `settings-hubsettings.sharing_from_config` | en | Set in the hub's configuration file; change it there. | Set in the Persona server's configuration file; change it there. |
|  | zh-Hans | 写在 hub 的配置文件里，请在那里修改。 | 写在 Persona 服务器的配置文件里，请在那里修改。 |
|  | ja | ハブの設定ファイルで指定されています。そちらで変更してください。 | Persona サーバーの設定ファイルで指定されています。そちらで変更してください。 |
| `settings-hubsettings.sharing_private_hint` | en | This hub is only reachable on a private network, so people outside your network can't open shared links. Set an internet address that reaches this hub to turn sharing on. | This Persona server is only reachable on a private network, so people outside your network can't open shared links. Set an internet address that reaches this Persona server to turn sharing on. |
|  | zh-Hans | 这个 hub 目前只能在内网访问，外部的人打不开分享链接。设置一个能从公网访问到这个 hub 的地址后即可分享。 | 这台 Persona 服务器目前只能在内网访问，外部的人打不开分享链接。设置一个能从公网访问到这台 Persona 服务器的地址后即可分享。 |
|  | ja | このハブはプライベートネットワーク内からしか開けないため、外部の人がリンクを開けません。共有を使うには、インターネットからこのハブに届くアドレスを設定してください。 | この Persona サーバーはプライベートネットワーク内からしか開けないため、外部の人がリンクを開けません。共有を使うには、インターネットからこの Persona サーバーに届くアドレスを設定してください。 |
| `settings-hubsettings.sharing_private_needs_admin` | en | This hub is only reachable on a private network. Only the person who manages this hub can set an internet address for sharing. | This Persona server is only reachable on a private network. Only the person who manages this Persona server can set an internet address for sharing. |
|  | zh-Hans | 这个 hub 目前只能在内网访问。只有管理这个 hub 的人可以设置公网分享地址。 | 这台 Persona 服务器目前只能在内网访问。只有管理这台 Persona 服务器的人可以设置公网分享地址。 |
|  | ja | このハブはプライベートネットワーク内からしか開けません。インターネットから開ける共有アドレスを設定できるのは、このハブを管理している人だけです。 | この Persona サーバーはプライベートネットワーク内からしか開けません。インターネットから開ける共有アドレスを設定できるのは、この Persona サーバーを管理している人だけです。 |
| `settings-hubsettings.sharing_restored_default` | en | Using this hub's address for sharing | Using this Persona server's address for sharing |
|  | zh-Hans | 已恢复使用这个 hub 的默认地址 | 已恢复使用这台 Persona 服务器的默认地址 |
|  | ja | このハブのアドレスで共有するように戻しました | この Persona サーバーのアドレスで共有するように戻しました |
| `settings-hubsettings.sharing_site_config` | en | The sharing address is set in the hub's configuration file. Change it there. | The sharing address is set in the Persona server's configuration file. Change it there. |
|  | zh-Hans | 分享地址写在 hub 的配置文件里，请在那里修改。 | 分享地址写在 Persona 服务器的配置文件里，请在那里修改。 |
|  | ja | 共有アドレスはハブの設定ファイルで指定されています。そちらで変更してください。 | 共有アドレスは Persona サーバーの設定ファイルで指定されています。そちらで変更してください。 |
| `settings-hubsettings.sharing_site_conflict` | en | This address is already used for published pages or previews on this hub. Choose another one. | This address is already used for published pages or previews on this Persona server. Choose another one. |
|  | zh-Hans | 这个地址已经用于这个 hub 的已发布网页或预览，请换一个。 | 这个地址已经用于这台 Persona 服务器的已发布网页或预览，请换一个。 |
|  | ja | このアドレスは、このハブの公開ページまたはプレビューですでに使われています。別のアドレスを選んでください。 | このアドレスは、この Persona サーバーの公開ページまたはプレビューですでに使われています。別のアドレスを選んでください。 |
| `settings-hubsettings.sharing_site_member_hub` | en | This hub is linked to another hub. Set the sharing address on that hub. | This Persona server is linked to another Persona server. Set the sharing address on that Persona server. |
|  | zh-Hans | 这个 hub 连在另一个 hub 下，请在那个 hub 上设置分享地址。 | 这台 Persona 服务器连在另一台 Persona 服务器下，请在那台 Persona 服务器上设置分享地址。 |
|  | ja | このハブは別のハブにつながっています。そのハブで共有アドレスを設定してください。 | この Persona サーバーは別の Persona サーバーにつながっています。その Persona サーバーで共有アドレスを設定してください。 |
| `settings-hubsettings.sharing_site_needs_admin` | en | Only the person who manages this hub can change it. | Only the person who manages this Persona server can change it. |
|  | zh-Hans | 只有管理这个 hub 的人可以修改。 | 只有管理这台 Persona 服务器的人可以修改。 |
|  | ja | 変更できるのは、このハブを管理している人だけです。 | 変更できるのは、この Persona サーバーを管理している人だけです。 |
| `settings-hubsettings.sharing_site_private_network` | en | Sharing links are off because this hub only works on your private network. | Sharing links are off because this Persona server only works on your private network. |
|  | zh-Hans | 这个 hub 只在你的内网里使用，所以分享链接已关闭。 | 这台 Persona 服务器只在你的内网里使用，所以分享链接已关闭。 |
|  | ja | このハブはプライベートネットワーク内だけで使われるため、共有リンクはオフです。 | この Persona サーバーはプライベートネットワーク内だけで使われるため、共有リンクはオフです。 |
| `settings-hubsettings.sharing_use_default` | en | Use hub address | Use Persona server address |
|  | ja | ハブのアドレスを使う | Persona サーバーのアドレスを使う |
| `settings-hubsettings.sharing_using_default` | en | Using this hub's address by default. | Using this Persona server's address by default. |
|  | zh-Hans | 默认使用这个 hub 自己的地址。 | 默认使用这台 Persona 服务器自己的地址。 |
|  | ja | デフォルトでこのハブ自身のアドレスを使っています。 | デフォルトでこの Persona サーバー自身のアドレスを使っています。 |
| `settings-hubsettings.unsupported` | en | This hub is too old to check and update its version here. Update it once with install.sh on the hub machine, and it will work. | This Persona server is too old to check and update its version here. Update it once with install.sh on the computer running the Persona server, and it will work. |
|  | zh-Hans | 当前服务端版本过旧，暂不支持在此查看或更新版本。请先在服务端所在机器上运行 install.sh 完成一次更新，之后即可正常使用。 | 当前 Persona 服务器版本过旧，暂不支持在此查看或更新版本。请先在运行 Persona 服务器的电脑上运行 install.sh 完成一次更新，之后即可正常使用。 |
|  | ja | このハブはバージョンが古いため、ここでバージョンの確認やアップデートはできません。ハブのマシンで install.sh を使って一度アップデートすると使えるようになります。 | この Persona サーバーはバージョンが古いため、ここでバージョンの確認やアップデートはできません。Persona サーバーを動かしているコンピューターで install.sh を使って一度アップデートすると使えるようになります。 |
| `settings-hubsettings.update_footer` | en | The update waits until the assistant and all agents are idle before restarting the hub. If the new version won't start, it rolls back on its own. Connections drop briefly during the restart. | The update waits until the assistant and all agents are idle before restarting the Persona server. If the new version won't start, it rolls back on its own. Connections drop briefly during the restart. |
|  | zh-Hans | 更新会等待助手及所有 Agent 空闲后再重启服务端；如果新版本无法启动，系统将自动回滚至上一版本。重启期间连接会短暂断开。 | 更新会等待助手及所有 Agent 空闲后再重启 Persona 服务器；如果新版本无法启动，系统将自动回滚至上一版本。重启期间连接会短暂断开。 |
|  | ja | アップデートは、アシスタントとすべてのエージェントがアイドルになってからハブを再起動します。新しいバージョンが起動しない場合は自動で前のバージョンに戻ります。再起動中は接続が一時的に切れます。 | アップデートは、アシスタントとすべてのエージェントがアイドルになってから Persona サーバーを再起動します。新しいバージョンが起動しない場合は自動で前のバージョンに戻ります。再起動中は接続が一時的に切れます。 |
| `settings-hubsettings.update_hub` | en | Update hub | Update Persona server |
|  | zh-Hans | 更新服务端 | 更新 Persona 服务器 |
|  | ja | ハブをアップデート | Persona サーバーをアップデート |
| `settings-hubsettings.upgrade_affected_hub_api` | en | Hub API | Persona server API |
|  | zh-Hans | 服务端接口 | Persona 服务器接口 |
|  | ja | ハブ API | Persona サーバー API |
| `settings-hubsettings.upgrade_affected_hub_database` | en | Hub database | Persona server database |
|  | zh-Hans | 服务端数据库 | Persona 服务器数据库 |
|  | ja | ハブデータベース | Persona サーバーのデータベース |
| `settings-hubsettings.upgrade_code_api_mcp_change` | en | Hub API or MCP tool interfaces change in this update. | Persona server API or MCP tool interfaces change in this update. |
|  | zh-Hans | 此更新包含服务端接口或 MCP 工具的变更。 | 此更新包含 Persona 服务器接口或 MCP 工具的变更。 |
|  | ja | このアップデートにはハブ API または MCP ツールの変更が含まれます。 | このアップデートには Persona サーバー API または MCP ツールの変更が含まれます。 |
| `settings-hubsettings.upgrade_code_configuration_incompatible` | en | Hub configuration is incompatible with this update. | Persona server configuration is incompatible with this update. |
|  | zh-Hans | 当前服务端配置与目标版本不兼容。 | 当前 Persona 服务器配置与目标版本不兼容。 |
|  | ja | 現在のハブ設定がこのアップデートと互換性がありません。 | 現在の Persona サーバーの設定がこのアップデートと互換性がありません。 |
| `settings-hubsettings.upgrade_gate_recovery_blocked` | en | Updating is disabled until recovery is completed on the hub machine. | Updating is disabled until recovery is completed on the computer running the Persona server. |
|  | zh-Hans | 请先在服务端所在机器上完成恢复处理，再执行更新。 | 请先在运行 Persona 服务器的电脑上完成恢复处理，再执行更新。 |
|  | ja | ハブのマシンで復旧が完了するまでアップデートは無効です。 | Persona サーバーを動かしているコンピューターで復旧が完了するまでアップデートは無効です。 |
| `settings-hubsettings.upgrade_next_step_inspect_local_recovery` | en | Inspect the local recovery checklist on the hub machine. Do not force a downgrade. | Inspect the local recovery checklist on the computer running the Persona server. Do not force a downgrade. |
|  | zh-Hans | 请先在服务端所在机器上查看本地恢复清单，切勿强行降级。 | 请先在运行 Persona 服务器的电脑上查看本地恢复清单，切勿强行降级。 |
|  | ja | ハブのマシンでローカル復旧チェックリストを確認してください。強制ダウングレードは行わないでください。 | Persona サーバーを動かしているコンピューターでローカル復旧チェックリストを確認してください。強制ダウングレードは行わないでください。 |
| `settings-hubsettings.upgrade_next_step_review_configuration` | en | Adjust hub.json on the hub machine, then check for updates again. | Adjust hub.json on the computer running the Persona server, then check for updates again. |
|  | zh-Hans | 请在服务端所在机器上调整 hub.json 配置后，重新检查更新。 | 请在运行 Persona 服务器的电脑上调整 hub.json 配置后，重新检查更新。 |
|  | ja | ハブのマシンで hub.json を調整してから、再度アップデートを確認してください。 | Persona サーバーを動かしているコンピューターで hub.json を調整してから、再度アップデートを確認してください。 |
| `settings-hubsettings.upgrade_next_step_update_client` | en | Update the affected Persona apps before upgrading the hub. | Update the affected Persona apps before upgrading the Persona server. |
|  | zh-Hans | 请先更新受影响的 Persona 客户端，再升级服务端。 | 请先更新受影响的 Persona 客户端，再升级 Persona 服务器。 |
|  | ja | ハブをアップグレードする前に、対象の Persona アプリを更新してください。 | Persona サーバーをアップグレードする前に、対象の Persona アプリを更新してください。 |
| `settings-hubsettings.upgrade_phase_desc_confirming` | en | Verifying the upgraded hub before finishing the update. | Verifying the upgraded Persona server before finishing the update. |
|  | ja | アップデート完了前に新しいハブの動作を確認しています。 | アップデート完了前に新しい Persona サーバーの動作を確認しています。 |
| `settings-hubsettings.upgrade_recovery_blocked_body` | en | A controlled upgrade may have already changed data, so automatic rollback and new updates are paused to protect compatibility. Follow the local recovery checklist on the hub machine and do not force a downgrade. | A controlled upgrade may have already changed data, so automatic rollback and new updates are paused to protect compatibility. Follow the local recovery checklist on the computer running the Persona server and do not force a downgrade. |
|  | zh-Hans | 受控升级可能已修改数据库状态，为保护数据兼容性，系统已禁止自动回退并暂停新的更新操作。请按服务端本机恢复清单排查处理，切勿强行降级。 | 受控升级可能已修改数据库状态，为保护数据兼容性，系统已禁止自动回退并暂停新的更新操作。请按运行 Persona 服务器的电脑上的本地恢复清单排查处理，切勿强行降级。 |
|  | ja | 制御アップデートによりデータが変更された可能性があるため、互換性保護のため自動ロールバックと新規アップデートを一時停止しています。ハブのマシン上のローカル復旧チェックリストを確認し、強制ダウングレードは行わないでください。 | 制御アップデートによりデータが変更された可能性があるため、互換性保護のため自動ロールバックと新規アップデートを一時停止しています。Persona サーバーを動かしているコンピューター上のローカル復旧チェックリストを確認し、強制ダウングレードは行わないでください。 |
| `settings-hubsettings.version_error` | en | Couldn't read the hub's version: {error} | Couldn't read the Persona server's version: {error} |
|  | zh-Hans | 无法读取服务端版本：{error} | 无法读取 Persona 服务器版本：{error} |
|  | ja | ハブのバージョンを読み込めませんでした：{error} | Persona サーバーのバージョンを読み込めませんでした：{error} |
| `settings-inbox-twin.legacy` | en | Update your hub to see and change this setting. | Update your Persona server to see and change this setting. |
|  | zh-Hans | 更新中枢后即可查看和更改此设置。 | 更新 Persona 服务器后即可查看和更改此设置。 |
|  | ja | ハブを更新すると、この設定を確認、変更できます。 | Persona サーバーを更新すると、この設定を確認、変更できます。 |
| `settings-inbox-twin.read_only` | en | This hub can only show the current setting. | This Persona server can only show the current setting. |
|  | zh-Hans | 此中枢只能显示当前设置。 | 此 Persona 服务器只能显示当前设置。 |
|  | ja | このハブでは現在の設定を確認できます。 | この Persona サーバーでは現在の設定を確認できます。 |
| `settings-knowledge.external_change` | en | The hub reported a selection change. Reload and reconcile before saving this draft. | The Persona server reported a selection change. Reload and reconcile before saving this draft. |
|  | zh-Hans | hub 中的知识库选择设置已发生变化，请先重新加载并核对后再保存草稿。 | Persona 服务器中的知识库选择设置已发生变化，请先重新加载并核对后再保存草稿。 |
|  | ja | hub から設定変更が通知されました。再読み込みして調整してから保存してください。 | Persona サーバーから設定変更が通知されました。再読み込みして調整してから保存してください。 |
| `settings-knowledge.unsupported` | en | This selection document is unsupported or invalid. Nothing has been replaced. Reload after checking the hub version. | This selection document is unsupported or invalid. Nothing has been replaced. Reload after checking the Persona server version. |
|  | zh-Hans | 当前知识库选择配置不受支持或格式无效，未替换任何内容。请检查 hub 版本后重新加载。 | 当前知识库选择配置不受支持或格式无效，未替换任何内容。请检查 Persona 服务器版本后重新加载。 |
|  | ja | 未対応または無効な選択設定です。内容は置換していません。hub のバージョンを確認して再読み込みしてください。 | 未対応または無効な選択設定です。内容は置換していません。Persona サーバーのバージョンを確認して再読み込みしてください。 |
| `settings-labs.manager_restart_err_quiesced` | en | The hub is paused for maintenance or backup. Try restarting again shortly. | The Persona server is paused for maintenance or backup. Try restarting again shortly. |
| `settings-labs.terminal_local_output_rollback` | en | Turn this off to receive output through the hub again. Your terminal stays open. | Turn this off to receive output through the Persona server again. Your terminal stays open. |
|  | zh-Hans | 关闭后，终端会继续通过 Hub 接收输出，无需重新打开。 | 关闭后，终端会继续通过 Persona 服务器接收输出，无需重新打开。 |
|  | ja | オフにするとハブ経由で出力を受け取ります。ターミナルは開いたままです。 | オフにすると Persona サーバー経由で出力を受け取ります。ターミナルは開いたままです。 |
| `settings-larkdisplay.shared` | en | Shared with the Lark gateway's web page for the hub's current Lark account. Only changes what is shown, not what is kept. | Shared with the Lark gateway's web page for the Persona server's current Lark account. Only changes what is shown, not what is kept. |
|  | zh-Hans | 此设置与飞书网关网页端共用，并跟随当前 hub 登录的飞书账号。仅影响消息显示方式，不改变实际保存的内容。 | 此设置与飞书网关网页端共用，并跟随当前 Persona 服务器登录的飞书账号。仅影响消息显示方式，不改变实际保存的内容。 |
|  | ja | ハブで現在使っているLarkアカウントの設定を、LarkゲートウェイのWebページと共有します。変わるのは表示だけで、保存されたデータには影響しません。 | Persona サーバーで現在使っているLarkアカウントの設定を、LarkゲートウェイのWebページと共有します。変わるのは表示だけで、保存されたデータには影響しません。 |
| `settings-livereplies.footer` | en | When on, the Claude Code sessions Persona starts on this computer send their replies while Claude writes them, so the web and the Persona apps on iPhone and Mac show the text sooner. The cost: in this computer's terminal, replies appear a few lines at a time instead of word by word. The hub keeps this switch, not ~/.claude/settings.json; with “Change all online machines” on above, the other online computers change too. A change applies to sessions started after it; a session that is already running changes once Claude restarts. | When on, the Claude Code sessions Persona starts on this computer send their replies while Claude writes them, so the web and the Persona apps on iPhone and Mac show the text sooner. The cost: in this computer's terminal, replies appear a few lines at a time instead of word by word. The Persona server keeps this switch, not ~/.claude/settings.json; with “Change all online machines” on above, the other online computers change too. A change applies to sessions started after it; a session that is already running changes once Claude restarts. |
|  | zh-Hans | 开启后，Persona 在这台电脑上启动的 Claude Code 会话会在生成回复时实时发送，网页端以及 iPhone 和 Mac 上的 Persona App 都能更快看到内容；代价是本机终端中的回复会按块（一次数行）而非逐字显示。此开关保存在 hub 上，不会修改 ~/.claude/settings.json；若开启了上方的「同时修改所有在线机器」，其他在线电脑也会同步更改。更改仅对之后启动的新会话生效，运行中的会话需待 Claude 重启后才会生效。 | 开启后，Persona 在这台电脑上启动的 Claude Code 会话会在生成回复时实时发送，网页端以及 iPhone 和 Mac 上的 Persona App 都能更快看到内容；代价是本机终端中的回复会按块（一次数行）而非逐字显示。此开关保存在 Persona 服务器上，不会修改 ~/.claude/settings.json；若开启了上方的「同时修改所有在线机器」，其他在线电脑也会同步更改。更改仅对之后启动的新会话生效，运行中的会话需待 Claude 重启后才会生效。 |
|  | ja | オンにすると、Persona がこのコンピューターで起動した Claude Code セッションは Claude が書いている途中の返信を送るため、Web と iPhone・Mac の Persona アプリで文字を早く確認できます。代わりに、このコンピューターのターミナルでは返信が一語ずつではなく数行ずつ表示されます。この設定はハブに保存され、~/.claude/settings.json は変更しません。上の「オンラインの全マシンに適用」がオンのときは、ほかのオンラインのコンピューターも一緒に変わります。変更はその後に起動したセッションに適用され、実行中のセッションは Claude を再起動すると切り替わります。 | オンにすると、Persona がこのコンピューターで起動した Claude Code セッションは Claude が書いている途中の返信を送るため、Web と iPhone・Mac の Persona アプリで文字を早く確認できます。代わりに、このコンピューターのターミナルでは返信が一語ずつではなく数行ずつ表示されます。この設定は Persona サーバーに保存され、~/.claude/settings.json は変更しません。上の「オンラインの全マシンに適用」がオンのときは、ほかのオンラインのコンピューターも一緒に変わります。変更はその後に起動したセッションに適用され、実行中のセッションは Claude を再起動すると切り替わります。 |
| `settings-managers.delete_builtin` | en | The assistant the hub runs itself can't be deleted | The assistant the Persona server runs itself can't be deleted |
|  | zh-Hans | 无法删除由 hub 自身运行的助手。 | 无法删除由 Persona 服务器自身运行的助手。 |
|  | ja | ハブ自身が動かすアシスタントは削除できません | Persona サーバー自身が動かすアシスタントは削除できません |
| `settings-managers.delete_machines` | zh-Hans | 其名下的 {count} 台电脑将归还给 hub 内置助手。 | 其名下的 {count} 台电脑将归还给 Persona 服务器内置助手。 |
|  | ja | このアシスタントの {count} 台のコンピューターは hub 自身のアシスタントに戻ります。 | このアシスタントの {count} 台のコンピューターは Persona サーバー自身のアシスタントに戻ります。 |
| `settings-managers.delete_machines_one` | en | Its {count} computer goes back to the hub's own assistant. | Its {count} computer goes back to the Persona server's own assistant. |
| `settings-managers.delete_machines_other` | en | Its {count} computers go back to the hub's own assistant. | Its {count} computers go back to the Persona server's own assistant. |
| `settings-managers.deploy_hub` | en | The hub's own | Built into the Persona server |
|  | zh-Hans | hub 内置 | Persona 服务器内置 |
|  | ja | ハブ内蔵 | Persona サーバー内蔵 |
| `settings-managers.err_builtin` | en | The hub runs this assistant itself. It can't be deleted or installed elsewhere | The Persona server runs this assistant itself. It can't be deleted or installed elsewhere |
|  | zh-Hans | 此助手由 hub 自身运行，无法删除或更换安装位置。 | 此助手由 Persona 服务器自身运行，无法删除或更换安装位置。 |
|  | ja | これはハブ自身が動かすアシスタントです。削除や別の場所へのインストールはできません | これは Persona サーバー自身が動かすアシスタントです。削除や別の場所へのインストールはできません |
| `settings-managers.unsupported` | en | This hub's version doesn't support assistants yet. Update the hub and come back. | This Persona server's version doesn't support assistants yet. Update the Persona server and come back. |
|  | zh-Hans | 当前 hub 版本暂不支持助手，请升级 hub 后再试。 | 当前 Persona 服务器版本暂不支持助手，请升级 Persona 服务器后再试。 |
|  | ja | このハブのバージョンはまだアシスタントに対応していません。ハブをアップデートしてからもう一度開いてください。 | この Persona サーバーのバージョンはまだアシスタントに対応していません。Persona サーバーをアップデートしてからもう一度開いてください。 |
| `settings-manualread.hint` | en | Opening a conversation or an Agent no longer clears Unread; use Mark as read in the chat or the row's menu. Off by default. Saved on the hub, so your phone and every browser match. | Opening a conversation or an Agent no longer clears Unread; use Mark as read in the chat or the row's menu. Off by default. Saved on the Persona server, so your phone and every browser match. |
|  | zh-Hans | 打开会话或 Agent 时不再自动清除未读，需在聊天页或行菜单里点“标记已读”。默认关闭。保存在 hub 上，手机和所有浏览器保持一致。 | 打开会话或 Agent 时不再自动清除未读，需在聊天页或行菜单里点“标记已读”。默认关闭。保存在 Persona 服务器上，手机和所有浏览器保持一致。 |
|  | ja | 会話や Agent を開いても未読は消えません。チャットまたは行のメニューの「既読にする」を使います。既定はオフ。hub に保存され、スマートフォンとすべてのブラウザで共通です。 | 会話や Agent を開いても未読は消えません。チャットまたは行のメニューの「既読にする」を使います。既定はオフ。Persona サーバーに保存され、スマートフォンとすべてのブラウザで共通です。 |
| `settings-manualread.old_hub` | en | This hub doesn't support it yet. Update the hub to use it. | This Persona server doesn't support it yet. Update the Persona server to use it. |
|  | zh-Hans | 这个 hub 还不支持此设置，更新 hub 后可用。 | 这台 Persona 服务器还不支持此设置，更新 Persona 服务器后可用。 |
|  | ja | この hub はまだ対応していません。hub を更新すると使えます。 | この Persona サーバーはまだ対応していません。Persona サーバーを更新すると使えます。 |
| `settings-messages.collab_hint` | en | Puts groups of your Agents in Messages. Off by default; applies to the whole hub. | Puts groups of your Agents in Messages. Off by default; applies to the whole Persona server. |
|  | zh-Hans | 在消息页里放入由你的 Agent 组成的群。默认关闭，对整个 hub 生效。 | 在消息页里放入由你的 Agent 组成的群。默认关闭，对整个 Persona 服务器生效。 |
|  | ja | あなたの Agent によるグループをメッセージに追加します。既定ではオフで、hub 全体に適用されます。 | あなたの Agent によるグループをメッセージに追加します。既定ではオフで、Persona サーバー全体に適用されます。 |
| `settings-messages.sources_empty` | en | No messaging sources installed on this hub yet. | No messaging sources installed on this Persona server yet. |
|  | zh-Hans | 当前服务端尚未安装任何消息源扩展。 | 当前 Persona 服务器尚未安装任何消息源扩展。 |
|  | ja | このハブにインストールされたメッセージソースはまだありません。 | この Persona サーバーにインストールされたメッセージソースはまだありません。 |
| `settings-meta.server` | zh-Hans | 服务端全局 | 服务器全局 |
| `settings-modelconfiguration.api_test_effort` | en | This hub cannot verify the selected reasoning effort. Update the hub, then test again. | This Persona server cannot verify the selected reasoning effort. Update the Persona server, then test again. |
|  | zh-Hans | 当前服务端无法验证所选的思考深度，请升级服务端后重试。 | 当前 Persona 服务器无法验证所选的思考深度，请升级 Persona 服务器后重试。 |
|  | ja | このハブでは選択した推論の強度を検証できません。ハブを更新して再試行してください。 | この Persona サーバーでは選択した推論の強度を検証できません。Persona サーバーを更新して再試行してください。 |
| `settings-modelconfiguration.api_test_inheritance` | en | Choose explicit values to test these edits. This hub cannot preview a change to inherited settings. | Choose explicit values to test these edits. This Persona server cannot preview a change to inherited settings. |
|  | zh-Hans | 请指定具体参数后再测试当前编辑内容。当前服务端暂不支持预览继承配置的变更。 | 请指定具体参数后再测试当前编辑内容。当前 Persona 服务器暂不支持预览继承配置的变更。 |
|  | ja | 現在の変更をテストするには値を明示的に選んでください。このハブでは継承設定の変更をプレビューできません。 | 現在の変更をテストするには値を明示的に選んでください。この Persona サーバーでは継承設定の変更をプレビューできません。 |
| `settings-modelconfiguration.no_purposes` | en | The hub has no model uses to configure yet | The Persona server has no model uses to configure yet |
|  | zh-Hans | 当前服务端暂无可配置模型的用途 | 当前 Persona 服务器暂无可配置模型的用途 |
|  | ja | ハブに設定できるモデルの用途はまだありません | Persona サーバーに設定できるモデルの用途はまだありません |
| `settings-modelconfiguration.safety_approvals_empty` | en | This hub has no permission settings you can change. | This Persona server has no permission settings you can change. |
|  | zh-Hans | 此服务端没有可修改的权限设置。 | 此 Persona 服务器没有可修改的权限设置。 |
|  | ja | この Hub には変更できる権限設定がありません。 | この Persona サーバーには変更できる権限設定がありません。 |
| `settings-modelconfiguration.unsupported` | en | This hub is too old to configure models here. Update the hub first. | This Persona server is too old to configure models here. Update the Persona server first. |
|  | zh-Hans | 当前服务端版本较旧，暂不支持在此配置模型，请先升级服务端。 | 当前 Persona 服务器版本较旧，暂不支持在此配置模型，请先升级 Persona 服务器。 |
|  | ja | このハブは古いため、ここではモデルを設定できません。先にハブを更新してください。 | この Persona サーバーは古いため、ここではモデルを設定できません。先に Persona サーバーを更新してください。 |
| `settings-modelprofiles.unsupported_clear` | en | This hub does not support clearing all model profiles yet. Update the hub and try again. | This Persona server does not support clearing all model profiles yet. Update the Persona server and try again. |
|  | zh-Hans | 当前服务端暂不支持清空全部模型方案，请升级服务端后再试。 | 当前 Persona 服务器暂不支持清空全部模型方案，请升级 Persona 服务器后再试。 |
|  | ja | このハブはすべてのモデルプロファイルの一括消去にまだ対応していません。ハブを更新してからお試しください。 | この Persona サーバーはすべてのモデルプロファイルの一括消去にまだ対応していません。Persona サーバーを更新してからお試しください。 |
| `settings-modelprofiles.unsupported_deactivate` | en | This hub does not support turning off the active profile yet. Update the hub and try again. | This Persona server does not support turning off the active profile yet. Update the Persona server and try again. |
|  | zh-Hans | 当前服务端暂不支持停用激活方案，请升级服务端后再试。 | 当前 Persona 服务器暂不支持停用激活方案，请升级 Persona 服务器后再试。 |
|  | ja | このハブは使用中プロファイルのオフにまだ対応していません。ハブを更新してからお試しください。 | この Persona サーバーは使用中プロファイルのオフにまだ対応していません。Persona サーバーを更新してからお試しください。 |
| `settings-modelprofiles.unsupported_delete` | en | This hub does not support deleting this profile yet. Update the hub and try again. | This Persona server does not support deleting this profile yet. Update the Persona server and try again. |
|  | zh-Hans | 当前服务端暂不支持删除此方案，请升级服务端后再试。 | 当前 Persona 服务器暂不支持删除此方案，请升级 Persona 服务器后再试。 |
|  | ja | このハブはこのプロファイルの削除にまだ対応していません。ハブを更新してからお試しください。 | この Persona サーバーはこのプロファイルの削除にまだ対応していません。Persona サーバーを更新してからお試しください。 |
| `settings-nav.tab_hub` | en | Server & updates | Persona server & updates |
|  | zh-Hans | 服务端与更新 | Persona 服务器与更新 |
|  | ja | サーバーと更新 | Persona サーバーと更新 |
| `settings-notifications.low_distraction_unsupported` | zh-Hans | 更新 Persona 服务端后即可使用此提醒规则。 | 更新 Persona 服务器后即可使用此提醒规则。 |
| `settings-notifications.system_on` | zh-Hans | Persona 打开时显示；浏览器和服务端支持时，关闭后也会送达 | Persona 打开时显示；浏览器和 Persona 服务器支持时，关闭后也会送达 |
| `settings-notifications.webpush_old_hub` | en | Update Persona in Settings › Server & updates to use this feature. | Update Persona in Settings › Persona server & updates to use this feature. |
|  | zh-Hans | 请在「设置 › 服务端与更新」中更新 Persona 后使用。 | 请在「设置 › Persona 服务器与更新」中更新 Persona 后使用。 |
|  | ja | この機能を使うには、「設定 › サーバーと更新」で Persona を更新してください。 | この機能を使うには、「設定 › Persona サーバーと更新」で Persona を更新してください。 |
| `settings-notifications.webpush_renewing` | en | On. Renewing the subscription with the hub’s new key… | On. Renewing the subscription with the Persona server’s new key… |
|  | zh-Hans | 已开启，正在使用服务端的新密钥更新订阅… | 已开启，正在使用 Persona 服务器的新密钥更新订阅… |
|  | ja | オン。hub の新しい鍵で登録し直しています… | オン。Persona サーバーの新しい鍵で登録し直しています… |
| `settings-notifications.webpush_subpath` | en | Not available while the hub is served under a sub-path. | Not available while the Persona server is served under a sub-path. |
|  | zh-Hans | 服务端部署在子路径下时不可用。 | Persona 服务器部署在子路径下时不可用。 |
|  | ja | hub をサブパスで公開している間は使えません。 | Persona サーバーをサブパスで公開している間は使えません。 |
| `settings-outbound.saved` | en | Approved setting read back from the server. | Approved setting read back from the Persona server. |
|  | zh-Hans | 已从服务端同步批准后的设置。 | 已从 Persona 服务器同步批准后的设置。 |
|  | ja | 承認された設定をサーバーから確認しました。 | 承認された設定を Persona サーバーから確認しました。 |
| `settings-park-watch.unconfirmed` | en | The hub did not confirm the command-watch approval setting. Reload before trying again. | The Persona server did not confirm the command-watch approval setting. Reload before trying again. |
|  | zh-Hans | Hub 未确认命令监控审批设置，请重新加载后再试。 | Persona 服务器未确认命令监控审批设置，请重新加载后再试。 |
|  | ja | Hub がコマンド監視の承認設定を確認しませんでした。再読み込みしてからもう一度お試しください。 | Persona サーバーがコマンド監視の承認設定を確認しませんでした。再読み込みしてからもう一度お試しください。 |
| `settings-providerimport.computer_hint` | en | Reads the aliases that run claude in this computer's ~/.zshrc, ~/.bashrc and ~/.bash_aliases, grouped by URL and key. The hub reads the keys from the computer; they never pass through the browser. | Reads the aliases that run claude in this computer's ~/.zshrc, ~/.bashrc and ~/.bash_aliases, grouped by URL and key. The Persona server reads the keys from the computer; they never pass through the browser. |
|  | zh-Hans | 读取这台电脑的 ~/.zshrc、~/.bashrc 和 ~/.bash_aliases 中调用 claude 的 alias，并按地址和 Key 分组。Key 由 hub 直接从该电脑读取，不会经过浏览器。 | 读取这台电脑的 ~/.zshrc、~/.bashrc 和 ~/.bash_aliases 中调用 claude 的 alias，并按地址和 Key 分组。Key 由 Persona 服务器直接从该电脑读取，不会经过浏览器。 |
|  | ja | このコンピューターの~/.zshrc、~/.bashrc、~/.bash_aliasesにあるclaudeを呼び出すaliasを読み込み、URLとKeyごとにまとめます。キーはハブがコンピューターから読み込み、ブラウザーは経由しません。 | このコンピューターの~/.zshrc、~/.bashrc、~/.bash_aliasesにあるclaudeを呼び出すaliasを読み込み、URLとKeyごとにまとめます。キーは Persona サーバーがコンピューターから読み込み、ブラウザーは経由しません。 |
| `settings-providerlink.paste` | en | Someone with their own hub can paste the link into Add provider › Paste a configuration. | Someone with their own Persona server can paste the link into Add provider › Paste a configuration. |
|  | zh-Hans | 拥有独立 hub 的用户可将此链接粘贴到「新增供应商 › 粘贴配置」中导入。 | 拥有独立 Persona 服务器的用户可将此链接粘贴到「新增供应商 › 粘贴配置」中导入。 |
|  | ja | 自分のハブを持っている人は、「プロバイダーを追加 › 設定を貼り付け」にリンクを貼り付けられます。 | 自分の Persona サーバーを持っている人は、「プロバイダーを追加 › 設定を貼り付け」にリンクを貼り付けられます。 |
| `settings-providerpaste.hub_old` | en | Couldn't read the text: the hub needs an update first. What you pasted is kept. | Couldn't read the text: the Persona server needs an update first. What you pasted is kept. |
|  | zh-Hans | 无法识别内容：请先升级 hub。你粘贴的内容已保留。 | 无法识别内容：请先升级 Persona 服务器。你粘贴的内容已保留。 |
|  | ja | 読み取れませんでした。先にハブを更新する必要があります。貼り付けた内容はそのままです。 | 読み取れませんでした。先に Persona サーバーを更新する必要があります。貼り付けた内容はそのままです。 |
| `settings-providerpaste.link_hub_old` | en | This hub can't open import links yet. Update it, then open the link again. | This Persona server can't open import links yet. Update it, then open the link again. |
|  | zh-Hans | 当前 hub 暂不支持打开导入链接。请先升级 hub，然后重新打开此链接。 | 当前 Persona 服务器暂不支持打开导入链接。请先升级 Persona 服务器，然后重新打开此链接。 |
|  | ja | このハブはまだインポートリンクを開けません。ハブを更新してから、もう一度リンクを開いてください。 | この Persona サーバーはまだインポートリンクを開けません。Persona サーバーを更新してから、もう一度リンクを開いてください。 |
| `settings-providerscope.api_hint` | en | The hub calls a direct API itself; the computers here can get the key too. | The Persona server calls a direct API itself; the computers here can get the key too. |
|  | zh-Hans | 直接 API 由 hub 自身调用；此处勾选的电脑也可以获取该 Key。 | 直接 API 由 Persona 服务器自身调用；此处勾选的电脑也可以获取该 Key。 |
|  | ja | 直接 API はハブが自分で呼び出します。ここのコンピューターもキーを受け取れます。 | 直接 API は Persona サーバーが自分で呼び出します。ここのコンピューターもキーを受け取れます。 |
| `settings-providerscope.no_machines` | en | No computers are connected to the hub yet. | No computers are connected to the Persona server yet. |
|  | zh-Hans | 目前尚未有电脑连接到 hub。 | 目前尚未有电脑连接到 Persona 服务器。 |
|  | ja | ハブにつながっているコンピューターはまだありません。 | Persona サーバーにつながっているコンピューターはまだありません。 |
| `settings-providerscope.push_hint` | en | Each computer fetches the key as soon as it connects, so launches keep working while the hub is unreachable. Off: a computer fetches it the first time it needs it. | Each computer fetches the key as soon as it connects, so launches keep working while the Persona server is unreachable. Off: a computer fetches it the first time it needs it. |
|  | zh-Hans | 开启后，电脑连上 hub 即会自动拉取 Key，即使 hub 离线也能正常启动。关闭后，电脑仅在首次使用时拉取。 | 开启后，电脑连上 Persona 服务器即会自动拉取 Key，即使 Persona 服务器离线也能正常启动。关闭后，电脑仅在首次使用时拉取。 |
|  | ja | 接続した時点でキーを取得するので、ハブに届かないときも起動できます。オフ: 初めて必要になったときに取得します。 | 接続した時点でキーを取得するので、Persona サーバーに届かないときも起動できます。オフ: 初めて必要になったときに取得します。 |
| `settings-providerscope.share_none` | en | No computers (hub only) | No computers (Persona server only) |
|  | zh-Hans | 不分发到电脑（仅 hub 使用） | 不分发到电脑（仅 Persona 服务器使用） |
|  | ja | コンピューターなし（ハブのみ） | コンピューターなし（Persona サーバーのみ） |
| `settings-providerscope.share_none_hint` | en | No computer gets the key. It stays on the hub, which still uses it for direct API calls such as triage and translation. | No computer gets the key. It stays on the Persona server, which still uses it for direct API calls such as triage and translation. |
|  | zh-Hans | 不会将 Key 下发给任何电脑，仅保存在 hub 上；hub 仍可使用它直接调用 API（如会话分诊和翻译）。 | 不会将 Key 下发给任何电脑，仅保存在 Persona 服务器上；Persona 服务器仍可使用它直接调用 API（如会话分诊和翻译）。 |
|  | ja | キーはどのコンピューターにも渡さず、ハブに残ります。ハブは振り分けや翻訳などの直接 API 呼び出しに引き続き使います。 | キーはどのコンピューターにも渡さず、Persona サーバーに残ります。Persona サーバーは振り分けや翻訳などの直接 API 呼び出しに引き続き使います。 |
| `settings-providerwizard.chat_effort_hint` | en | Chat Completions supports a saved default thinking effort and per-model effort metadata. On hubs that support Chat purpose effort, purpose editors can override the default; this wizard preserves both. | Chat Completions supports a saved default thinking effort and per-model effort metadata. On Persona servers that support Chat purpose effort, purpose editors can override the default; this wizard preserves both. |
|  | zh-Hans | Chat Completions 支持保存默认思考档位及各模型的档位元数据。在支持 Chat 用途思考档位的服务端上，用途编辑器可覆盖该默认设置；本向导会保留这两项配置。 | Chat Completions 支持保存默认思考档位及各模型的档位元数据。在支持 Chat 用途思考档位的 Persona 服务器上，用途编辑器可覆盖该默认设置；本向导会保留这两项配置。 |
|  | ja | Chat Completionsでは、保存済みのデフォルトの思考の強さとモデルごとの強さのメタデータを使用できます。Chatの用途別の強さに対応するハブでは、用途エディターでデフォルトを上書きでき、このウィザードでは両方を保持します。 | Chat Completionsでは、保存済みのデフォルトの思考の強さとモデルごとの強さのメタデータを使用できます。Chatの用途別の強さに対応する Persona サーバーでは、用途エディターでデフォルトを上書きでき、このウィザードでは両方を保持します。 |
| `settings-providerwizard.key_hint` | en | Stored encrypted on the hub and never returned by the API. | Stored encrypted on the Persona server and never returned by the API. |
|  | zh-Hans | 将在服务端中加密保存，且不会通过接口再次返回。 | 将在 Persona 服务器中加密保存，且不会通过接口再次返回。 |
|  | ja | ハブに暗号化して保存されます。APIから読み出すことはできません。 | Persona サーバーに暗号化して保存されます。APIから読み出すことはできません。 |
| `settings-providerwizard.key_hint_with` | en | {hint} Stored encrypted on the hub and never returned by the API. | {hint} Stored encrypted on the Persona server and never returned by the API. |
|  | zh-Hans | {hint} 将在服务端中加密保存，且不会通过接口再次返回。 | {hint} 将在 Persona 服务器中加密保存，且不会通过接口再次返回。 |
|  | ja | {hint} ハブに暗号化して保存されます。APIから読み出すことはできません。 | {hint} Persona サーバーに暗号化して保存されます。APIから読み出すことはできません。 |
| `settings-providerwizard.kind_api_hint` | en | The hub calls this API directly, for one-off uses like drafting replies, triage, translation and knowledge processing. It never starts an Agent. | The Persona server calls this API directly, for one-off uses like drafting replies, triage, translation and knowledge processing. It never starts an Agent. |
|  | zh-Hans | 由服务端直接调用该 API，用于起草回复、信息筛选、翻译和知识整理等一次性用途，不会启动 Agent。 | 由 Persona 服务器直接调用该 API，用于起草回复、信息筛选、翻译和知识整理等一次性用途，不会启动 Agent。 |
|  | ja | ハブがこのAPIを直接呼び出します。返信の下書き、仕分け、翻訳、ナレッジ処理など1回きりの用途に使い、Agentは起動しません。 | Persona サーバーがこのAPIを直接呼び出します。返信の下書き、仕分け、翻訳、ナレッジ処理など1回きりの用途に使い、Agentは起動しません。 |
| `settings-providerwizard.kind_launcher_hint` | en | Runs {agent} on your computers (main chat, Agents). With an address and key, the hub also calls it directly for drafting replies, triage and similar uses when there's no Direct API provider, without starting an Agent. | Runs {agent} on your computers (main chat, Agents). With an address and key, the Persona server also calls it directly for drafting replies, triage and similar uses when there's no Direct API provider, without starting an Agent. |
|  | zh-Hans | 在你的电脑上通过 {agent} 运行（用于主对话与 Agents）。填写地址和 Key 后，若未配置「直接 API」供应商，服务端也会直接调用它处理起草回复、信息筛选等用途，而不会启动 Agent。 | 在你的电脑上通过 {agent} 运行（用于主对话与 Agents）。填写地址和 Key 后，若未配置「直接 API」供应商，Persona 服务器也会直接调用它处理起草回复、信息筛选等用途，而不会启动 Agent。 |
|  | ja | お使いのコンピューターで{agent}として実行します（メインチャット、Agents）。アドレスとキーがあり「API直接」のプロバイダーがない場合は、返信の下書きや仕分けなどの用途にもハブが直接呼び出します。Agentは起動しません。 | お使いのコンピューターで{agent}として実行します（メインチャット、Agents）。アドレスとキーがあり「API直接」のプロバイダーがない場合は、返信の下書きや仕分けなどの用途にも Persona サーバーが直接呼び出します。Agentは起動しません。 |
| `settings-providerwizard.presets_failed` | en | Couldn't read the hub's providers: {error}. You can still add a custom compatible gateway. | Couldn't read the Persona server's providers: {error}. You can still add a custom compatible gateway. |
|  | zh-Hans | 无法读取服务端提供的供应商列表：{error}。你仍可添加自定义兼容网关。 | 无法读取 Persona 服务器提供的供应商列表：{error}。你仍可添加自定义兼容网关。 |
|  | ja | ハブのプロバイダーを読み込めません：{error}。カスタム互換ゲートウェイは追加できます。 | Persona サーバーのプロバイダーを読み込めません：{error}。カスタム互換ゲートウェイは追加できます。 |
| `settings-providerwizard.via_hint` | en | Which machine sends this connection’s requests. Choose one of your computers when the hub can’t reach the provider and that computer can; it must be online when a request goes out. | Which computer sends this connection’s requests. Choose one of your computers when the Persona server can’t reach the provider and that computer can; it must be online when a request goes out. |
|  | zh-Hans | 选择由哪台机器向此供应商发送请求。当服务端无法直连该供应商、而你的某台电脑可以访问时，可选择该电脑；发送请求时它必须保持在线。 | 选择由哪台电脑向此供应商发送请求。当 Persona 服务器无法直连该供应商、而你的某台电脑可以访问时，可选择该电脑；发送请求时它必须保持在线。 |
|  | ja | この接続のリクエストをどのマシンから送るかを選びます。ハブからプロバイダーに届かず、お使いのコンピューターからは届く場合はそのコンピューターを選んでください。リクエストを送るときはオンラインである必要があります。 | この接続のリクエストをどのコンピューターから送るかを選びます。Persona サーバーからプロバイダーに届かず、お使いのコンピューターからは届く場合はそのコンピューターを選んでください。リクエストを送るときはオンラインである必要があります。 |
| `settings-providerwizard.via_hub` | en | The hub itself | The Persona server itself |
|  | zh-Hans | 服务端自身 | Persona 服务器自身 |
|  | ja | ハブ自身 | Persona サーバー自身 |
| `settings-recovery.back` | en | Back to Hub | Back to Persona server |
|  | zh-Hans | 返回 Hub | 返回 Persona 服务器 |
|  | ja | Hub に戻る | Persona サーバーに戻る |
| `settings-recovery.create_footer` | en | Keep the bundle private: it contains private keys. Store a copy somewhere other than the hub machine. | Keep the bundle private: it contains private keys. Store a copy somewhere other than the computer running the Persona server. |
|  | zh-Hans | 备份包内含私钥，请妥善保密，并在 hub 机器之外另存一份副本。 | 备份包内含私钥，请妥善保密，并在运行 Persona 服务器的电脑之外另存一份副本。 |
|  | ja | バンドルには秘密鍵が含まれるため、厳重に管理してください。Hub マシン以外にもコピーを保管してください。 | バンドルには秘密鍵が含まれるため、厳重に管理してください。Persona サーバーを動かしているコンピューター以外にもコピーを保管してください。 |
| `settings-recovery.create_restart` | en | 3. Restart the hub and built-in assistant, then return here to inspect the new bundle. | 3. Restart the Persona server and built-in assistant, then return here to inspect the new bundle. |
|  | zh-Hans | 3. 重新启动 hub 和内置助手，然后返回此页面检查新生成的备份包。 | 3. 重新启动 Persona 服务器和内置助手，然后返回此页面检查新生成的备份包。 |
|  | ja | 3. Hub と内蔵アシスタントを再起動し、このページに戻って新しいバンドルを検査します。 | 3. Persona サーバーと内蔵アシスタントを再起動し、このページに戻って新しいバンドルを検査します。 |
| `settings-recovery.create_stop` | en | 1. On the hub machine, stop the hub and built-in assistant with your installation's service commands. This page will disconnect. | 1. On the computer running the Persona server, stop the Persona server and built-in assistant with your installation's service commands. This page will disconnect. |
|  | zh-Hans | 1. 在 hub 机器上，使用当前安装对应的服务命令停止 hub 和内置助手。执行后，此页面将断开连接。 | 1. 在运行 Persona 服务器的电脑上，使用当前安装对应的服务命令停止 Persona 服务器和内置助手。执行后，此页面将断开连接。 |
|  | ja | 1. Hub マシンで、インストールに対応するサービスコマンドを使い、Hub と内蔵アシスタントを停止します。このページは切断されます。 | 1. Persona サーバーを動かしているコンピューターで、インストールに対応するサービスコマンドを使い、Persona サーバーと内蔵アシスタントを停止します。このページは切断されます。 |
| `settings-recovery.entry_footer` | en | Whole-install bundles are separate from program backups for hub updates. | Whole-install bundles are separate from program backups for Persona server updates. |
|  | zh-Hans | 整站备份包与 hub 更新时创建的程序备份相互独立。 | 整站备份包与 Persona 服务器更新时创建的程序备份相互独立。 |
|  | ja | 全体インストールのバンドルは、Hub 更新のプログラムバックアップとは別です。 | 全体インストールのバンドルは、Persona サーバー更新のプログラムバックアップとは別です。 |
| `settings-recovery.old_hub` | en | This hub does not offer Recovery reads yet. Use the terminal guidance below; no bundle has been checked here. | This Persona server does not offer Recovery reads yet. Use the terminal guidance below; no bundle has been checked here. |
|  | zh-Hans | 当前 hub 暂不支持读取恢复信息。请参考下方的终端指引；本页面尚未检查任何备份包。 | 当前 Persona 服务器暂不支持读取恢复信息。请参考下方的终端指引；本页面尚未检查任何备份包。 |
|  | ja | この Hub は復旧情報の読み取りにまだ対応していません。以下のターミナル手順を使用してください。ここではバンドルをチェックしていません。 | この Persona サーバーは復旧情報の読み取りにまだ対応していません。以下のターミナル手順を使用してください。ここではバンドルをチェックしていません。 |
| `settings-recovery.overview_hint` | en | Persona never creates a consistent whole-install bundle while the hub is running. Checks happen only when you ask. | Persona never creates a consistent whole-install bundle while the Persona server is running. Checks happen only when you ask. |
|  | zh-Hans | hub 运行期间，Persona 不会创建一致的整站备份包。检查仅在你主动发起时执行。 | Persona 服务器运行期间，Persona 不会创建一致的整站备份包。检查仅在你主动发起时执行。 |
|  | ja | Persona は Hub の実行中に一貫性のある全体インストールバンドルを作成しません。チェックはあなたが要求したときだけ実行されます。 | Persona は Persona サーバーの実行中に一貫性のある全体インストールバンドルを作成しません。チェックはあなたが要求したときだけ実行されます。 |
| `settings-recovery.protect_databases` | en | Hub and built-in assistant databases | Persona server and built-in assistant databases |
|  | zh-Hans | hub 与内置助手数据库 | Persona 服务器与内置助手数据库 |
|  | ja | Hub と内蔵アシスタントのデータベース | Persona サーバーと内蔵アシスタントのデータベース |
| `settings-recovery.protect_footer` | en | Includes the hub and built-in assistant only. Independently hosted assistants are not included. Program backups for hub updates are separate. | Includes the Persona server and built-in assistant only. Independently hosted assistants are not included. Program backups for Persona server updates are separate. |
|  | zh-Hans | 仅包含 hub 与内置助手，不包含独立托管的助手。hub 更新时创建的程序备份独立管理。 | 仅包含 Persona 服务器与内置助手，不包含独立托管的助手。Persona 服务器更新时创建的程序备份独立管理。 |
|  | ja | Hub と内蔵アシスタントだけが対象です。独立してホストされるアシスタントは含まれません。Hub 更新のプログラムバックアップは別です。 | Persona サーバーと内蔵アシスタントだけが対象です。独立してホストされるアシスタントは含まれません。Persona サーバー更新のプログラムバックアップは別です。 |
| `settings-recovery.reason_configuration` | en | This installation's hub or built-in assistant database configuration is unavailable for verification. Offline inspection is still available. | This installation's Persona server or built-in assistant database configuration is unavailable for verification. Offline inspection is still available. |
|  | zh-Hans | 当前安装的 hub 或内置助手数据库配置不可用于验证，但仍可执行离线完整性检查。 | 当前安装的 Persona 服务器或内置助手数据库配置不可用于验证，但仍可执行离线完整性检查。 |
|  | ja | このインストールの Hub または内蔵アシスタントのデータベース設定を検証に使用できません。オフライン検査は引き続き利用できます。 | このインストールの Persona サーバーまたは内蔵アシスタントのデータベース設定を検証に使用できません。オフライン検査は引き続き利用できます。 |
| `settings-savedprompts.unsupported` | en | This assistant doesn't keep saved prompts yet. Update its hub to use them. | This assistant doesn't keep saved prompts yet. Update its Persona server to use them. |
|  | zh-Hans | 当前助手暂不支持常用提示词，请升级其 hub 后使用。 | 当前助手暂不支持常用提示词，请升级其 Persona 服务器后使用。 |
|  | ja | このアシスタントはまだプロンプトの保存に対応していません。ハブを更新すると使えます。 | このアシスタントはまだプロンプトの保存に対応していません。Persona サーバーを更新すると使えます。 |
| `settings-sent.no_database` | en | This hub runs without a database, so what was sent as you isn't recorded. | This Persona server runs without a database, so what was sent as you isn't recorded. |
|  | zh-Hans | 当前 hub 未启用数据库，因此不会记录以你的名义发出的内容。 | 当前 Persona 服务器未启用数据库，因此不会记录以你的名义发出的内容。 |
|  | ja | このハブにはデータベースがないため、あなたの名前で送信した内容は記録されません。 | この Persona サーバーにはデータベースがないため、あなたの名前で送信した内容は記録されません。 |
| `settings-sent.recall_no_database` | en | This hub runs without a database, so it can't recall messages. | This Persona server runs without a database, so it can't recall messages. |
|  | zh-Hans | 当前 hub 未启用数据库，无法撤回消息。 | 当前 Persona 服务器未启用数据库，无法撤回消息。 |
|  | ja | この Hub はデータベースなしで動作しているため、メッセージを取り消せません。 | この Persona サーバーはデータベースなしで動作しているため、メッセージを取り消せません。 |
| `settings-sent.recall_not_found` | en | This record is no longer on the hub. | This record is no longer on the Persona server. |
|  | zh-Hans | hub 上已不存在此记录。 | Persona 服务器上已不存在此记录。 |
|  | ja | この記録は Hub にもうありません。 | この記録は Persona サーバーにもうありません。 |
| `settings-sent.recall_unsupported` | en | This hub's version can't recall messages. Update the hub and try again. | This Persona server's version can't recall messages. Update the Persona server and try again. |
|  | zh-Hans | 当前 hub 版本暂不支持撤回消息，请升级 hub 后重试。 | 当前 Persona 服务器版本暂不支持撤回消息，请升级 Persona 服务器后重试。 |
|  | ja | この Hub のバージョンはメッセージの取り消しに対応していません。Hub を更新してから再試行してください。 | この Persona サーバーのバージョンはメッセージの取り消しに対応していません。Persona サーバーを更新してから再試行してください。 |
| `settings-sent.rule_error` | en | The hub could not confirm this change. Refresh to check the current state, then retry if needed. | The Persona server could not confirm this change. Refresh to check the current state, then retry if needed. |
|  | zh-Hans | hub 未能确认此次更改。请刷新查看当前状态，必要时再重试。 | Persona 服务器未能确认此次更改。请刷新查看当前状态，必要时再重试。 |
|  | ja | Hub が変更を確認できませんでした。更新して現在の状態を確認し、必要なら再試行してください。 | Persona サーバーが変更を確認できませんでした。更新して現在の状態を確認し、必要なら再試行してください。 |
| `settings-sent.rule_gone` | en | The hub could not find this rule. Refresh the list to check its current state. | The Persona server could not find this rule. Refresh the list to check its current state. |
|  | zh-Hans | hub 上未找到此规则，请刷新列表以查看最新状态。 | Persona 服务器上未找到此规则，请刷新列表以查看最新状态。 |
|  | ja | Hub にこのルールが見つかりません。リストを更新して現在の状態を確認してください。 | Persona サーバーにこのルールが見つかりません。リストを更新して現在の状態を確認してください。 |
| `settings-sent.rule_no_database` | en | This hub has no database to keep chat rules. Try again after a database is available. | This Persona server has no database to keep chat rules. Try again after a database is available. |
|  | zh-Hans | 当前 hub 未配置可用于保存聊天规则的数据库，请在数据库可用后重试。 | 当前 Persona 服务器未配置可用于保存聊天规则的数据库，请在数据库可用后重试。 |
|  | ja | この Hub にはチャットルールを保存するデータベースがありません。利用可能になってから再試行してください。 | この Persona サーバーにはチャットルールを保存するデータベースがありません。利用可能になってから再試行してください。 |
| `settings-sent.rule_row_unsupported` | en | This hub did not provide rule eligibility for this record. Update the hub to add a chat rule. | This Persona server did not provide rule eligibility for this record. Update the Persona server to add a chat rule. |
|  | zh-Hans | 当前 hub 未提供该记录的规则可用性信息，请升级 hub 后再添加聊天规则。 | 当前 Persona 服务器未提供该记录的规则可用性信息，请升级 Persona 服务器后再添加聊天规则。 |
|  | ja | この Hub は記録のルール適用可否を提供していません。追加するには Hub を更新してください。 | この Persona サーバーは記録のルール適用可否を提供していません。追加するには Persona サーバーを更新してください。 |
| `settings-sent.rule_store_failed` | en | This rule is temporarily off, but saving its removal failed. It may return after the hub restarts. Retry revoke to finish removing it. | This rule is temporarily off, but saving its removal failed. It may return after the Persona server restarts. Retry revoke to finish removing it. |
|  | zh-Hans | 此规则已暂时停用，但未能保存撤销结果，hub 重启后可能恢复生效。请重试撤销以彻底移除。 | 此规则已暂时停用，但未能保存撤销结果，Persona 服务器重启后可能恢复生效。请重试撤销以彻底移除。 |
|  | ja | ルールは一時的に無効ですが、削除の保存に失敗しました。Hub の再起動後に復活する可能性があります。取り消しを再試行してください。 | ルールは一時的に無効ですが、削除の保存に失敗しました。Persona サーバーの再起動後に復活する可能性があります。取り消しを再試行してください。 |
| `settings-sent.rule_unsupported` | en | This hub version does not support this chat rule action. Update the hub and retry. | This Persona server version does not support this chat rule action. Update the Persona server and retry. |
|  | zh-Hans | 当前 hub 版本不支持此聊天规则操作，请升级 hub 后重试。 | 当前 Persona 服务器版本不支持此聊天规则操作，请升级 Persona 服务器后重试。 |
|  | ja | この Hub のバージョンはこのルール操作に対応していません。更新後に再試行してください。 | この Persona サーバーのバージョンはこのルール操作に対応していません。更新後に再試行してください。 |
| `settings-sent.unsupported` | en | This hub's version doesn't record what was sent as you yet. Update the hub and come back. | This Persona server's version doesn't record what was sent as you yet. Update the Persona server and come back. |
|  | zh-Hans | 当前 hub 版本暂不支持记录以你的名义发出的内容，请升级 hub 后再查看。 | 当前 Persona 服务器版本暂不支持记录以你的名义发出的内容，请升级 Persona 服务器后再查看。 |
|  | ja | このハブのバージョンは、あなたの名前で送信した内容をまだ記録しません。ハブを更新してからもう一度開いてください。 | この Persona サーバーのバージョンは、あなたの名前で送信した内容をまだ記録しません。Persona サーバーを更新してからもう一度開いてください。 |
| `settings-translationsettings.local_note` | en | These settings are kept in this browser only. Your phone has its own translation settings: the hub translates new mail ahead of time for it, and the web app uses an existing translation when you open a mail. | These settings are kept in this browser only. Your phone has its own translation settings: the Persona server translates new mail ahead of time for it, and the web app uses an existing translation when you open a mail. |
|  | zh-Hans | 这些设置仅保存在当前浏览器中。手机端拥有独立的翻译设置：hub 会根据手机端设置提前翻译新邮件，网页端打开邮件时若有现成译文则会直接使用。 | 这些设置仅保存在当前浏览器中。手机端拥有独立的翻译设置：Persona 服务器会根据手机端设置提前翻译新邮件，网页端打开邮件时若有现成译文则会直接使用。 |
|  | ja | これらの設定はこのブラウザーにのみ保存されます。スマートフォンの翻訳設定はスマートフォン側のものです。ハブはその設定に従って新着メールを事前に翻訳し、Web版でメールを開いたときに訳文があればそれを使います。 | これらの設定はこのブラウザーにのみ保存されます。スマートフォンの翻訳設定はスマートフォン側のものです。Persona サーバーはその設定に従って新着メールを事前に翻訳し、Web版でメールを開いたときに訳文があればそれを使います。 |
| `settings-triagesettings.unsupported` | zh-Hans | 更新 Persona服务端后即可使用 Agent 自动跟进。 | 更新 Persona 服务器后即可使用 Agent 自动跟进。 |
| `settings-v2.back_to_hub` | en | Hub | Persona server |
|  | zh-Hans | Hub | Persona 服务器 |
|  | ja | Hub | Persona サーバー |
| `settings-v2.cat_hub` | en | Hub | Persona server |
|  | zh-Hans | Hub | Persona 服务器 |
|  | ja | Hub | Persona サーバー |
| `settings-v2.copy_unavailable` | en | Multi-assistant portable settings copy is unavailable on this Hub or assistant. | Multi-assistant portable settings copy is unavailable on this Persona server or assistant. |
|  | zh-Hans | 当前 Hub 或助手不支持多助手可移植设置复制。 | 当前 Persona 服务器或助手不支持多助手可移植设置复制。 |
|  | ja | この Hub またはアシスタントでは移植可能設定のコピーを利用できません。 | この Persona サーバーまたはアシスタントでは移植可能設定のコピーを利用できません。 |
| `settings-v2.devices_local_scope_hint` | en | Assistant preferences sync through the Hub; device display and shortcut choices stay local | Assistant preferences sync through the Persona server; device display and shortcut choices stay local |
|  | zh-Hans | 助手设置经由 Hub 跨端同步，本机显示与快捷键偏好仅作用于当前设备 | 助手设置经由 Persona 服务器跨端同步，本机显示与快捷键偏好仅作用于当前设备 |
|  | ja | アシスタント設定は Hub 経由で同期され、表示とショートカット設定はこの端末に留まります | アシスタント設定は Persona サーバー経由で同期され、表示とショートカット設定はこの端末に留まります |
| `settings-v2.hint_hub` | en | Hub updates, saved hubs, recovery bundles, workflow board, and about Persona | Persona server updates, saved servers, recovery bundles, workflow board, and about Persona |
|  | zh-Hans | Hub 版本更新、已保存 Hub、恢复包、工作流看板与关于 Persona | Persona 服务器版本更新、已保存的服务器、恢复包、工作流看板与关于 Persona |
|  | ja | Hub の更新、保存済み Hub、リカバリバンドル、ワークフローボード、Persona について | Persona サーバーの更新、保存済みサーバー、リカバリバンドル、ワークフローボード、Persona について |
| `settings-v2.recovery_subtitle` | en | Inspect, verify, and manage Hub recovery bundles | Inspect, verify, and manage Persona server recovery bundles |
|  | zh-Hans | 检查、校验与管理 Hub 恢复包 | 检查、校验与管理 Persona 服务器恢复包 |
|  | ja | Hub リカバリバンドルの確認・検証・管理 | Persona サーバーのリカバリバンドルの確認・検証・管理 |
| `settings-v2.voice_meetings_unavailable` | en | Voice and meeting controls are not advertised by this Hub. | Voice and meeting controls are not advertised by this Persona server. |
|  | zh-Hans | 当前 Hub 未提供语音与会议相关配置项。 | 当前 Persona 服务器未提供语音与会议相关配置项。 |
|  | ja | この Hub では音声および会議の設定項目が提供されていません。 | この Persona サーバーでは音声および会議の設定項目が提供されていません。 |
| `settings.devices_footer` | en | Each phone, watch, and browser has its own token. Revoking disconnects it immediately. The pairing hub token isn't listed here. | Each phone, watch, and browser has its own token. Revoking disconnects it immediately. The Persona server's pairing token isn't listed here. |
|  | zh-Hans | 每台手机、手表和浏览器均有独立 token，撤销后立即生效并断开连接。用于配对的服务端 token 不在此列。 | 每台手机、手表和浏览器均有独立 token，撤销后立即生效并断开连接。用于配对的 Persona 服务器 token 不在此列。 |
|  | ja | 各スマホ、Apple Watch、ブラウザーは専用トークンを使います。取り消すと即座に切断されます。ペアリング用ハブトークンは表示されません。 | 各スマホ、Apple Watch、ブラウザーは専用トークンを使います。取り消すと即座に切断されます。Persona サーバーのペアリング用トークンは表示されません。 |
| `settings.hub` | en | Hub | Persona server |
|  | zh-Hans | 服务端 | Persona 服务器 |
|  | ja | ハブ | Persona サーバー |
| `settings.hub_address` | en | Hub address | Persona server address |
|  | zh-Hans | 服务端 地址 | Persona 服务器地址 |
|  | ja | ハブのアドレス | Persona サーバーのアドレス |
| `settings.hub_machine_title` | en | Hub machine | Computer running the Persona server |
|  | zh-Hans | 服务端 所在机器 | 运行 Persona 服务器的电脑 |
|  | ja | ハブのマシン | Persona サーバーを動かしているコンピューター |
| `settings.install_insecure` | en | Open the hub over HTTPS to install | Open the Persona server over HTTPS to install |
|  | zh-Hans | 需通过 HTTPS 打开服务端才能安装 | 需通过 HTTPS 打开 Persona 服务器才能安装 |
|  | ja | インストールするには HTTPS のアドレスでハブを開いてください | インストールするには HTTPS のアドレスで Persona サーバーを開いてください |
| `settings.linked_hubs` | en | Linked hubs | Linked servers |
|  | zh-Hans | 互联的 服务端 | 互联 |
|  | ja | ハブ連携 | サーバー連携 |
| `settings.linked_hubs_hint` | en | Computers on these hubs are listed here too, reached through this hub | Computers on these Persona servers are listed here too, reached through this Persona server |
|  | zh-Hans | 这些互联服务端上的电脑也会列在此处，并通过当前服务端访问 | 这些互联的 Persona 服务器上的电脑也会列在此处，并通过当前 Persona 服务器访问 |
|  | ja | これらのハブのコンピューターもここに表示され、このハブ経由でアクセスします | これらの Persona サーバーのコンピューターもここに表示され、この Persona サーバー経由でアクセスします |
| `settings.managed_footer` | en | The server stores keys securely. It makes direct API requests and uses your computers to start Agents. | The Persona server stores keys securely. It makes direct API requests and uses your computers to start Agents. |
|  | zh-Hans | 服务端加密存储密钥。直接 API 请求由服务端发出，Agent 在你的电脑上启动。 | Persona 服务器加密存储密钥。直接 API 请求由 Persona 服务器发出，Agent 在你的电脑上启动。 |
|  | ja | キーはサーバーで暗号化して保存されます。API への直接リクエストはサーバーから送られ、Agent はお使いのコンピュータで起動します。 | キーは Persona サーバーで暗号化して保存されます。API への直接リクエストは Persona サーバーから送られ、Agent はお使いのコンピューターで起動します。 |
| `settings.show_botmux_hint` | en | Syncs across devices on this hub. Hiding sessions here keeps them available for tasks. | Syncs across devices on this Persona server. Hiding sessions here keeps them available for tasks. |
|  | zh-Hans | 在连接此 hub 的设备间同步。隐藏列表项不会影响任务继续使用这些会话。 | 在连接此 Persona 服务器的设备间同步。隐藏列表项不会影响任务继续使用这些会话。 |
|  | ja | このハブのデバイス間で同期します。非表示にしてもタスクには利用できます。 | この Persona サーバーのデバイス間で同期します。非表示にしてもタスクには利用できます。 |
| `settings.start_page_footer_local` | en | Saved in this browser only; this hub can't sync it to other devices yet. | Saved in this browser only; this Persona server can't sync it to other devices yet. |
|  | zh-Hans | 仅保存在当前浏览器；此服务端暂不支持跨设备同步。 | 仅保存在当前浏览器；此 Persona 服务器暂不支持跨设备同步。 |
|  | ja | このブラウザのみに保存されます。このハブはまだ他デバイスへ同期できません。 | このブラウザのみに保存されます。この Persona サーバーはまだ他デバイスへ同期できません。 |
| `settings.this_browser_footer` | en | Disconnecting signs this browser out and normally revokes its hub access when this browser has its own token and the hub confirms; if revocation is unavailable it still signs you out here. You'll need to pair again to use Persona here. Plain HTTP is default—use only on a local network or VPN. | Disconnecting signs this browser out and normally revokes its access to the Persona server when this browser has its own token and the Persona server confirms; if revocation is unavailable it still signs you out here. You'll need to pair again to use Persona here. Plain HTTP is default—use only on a local network or VPN. |
|  | zh-Hans | 断开会退出当前浏览器；当当前浏览器有独立 token 且 hub 确认撤销时，通常会一并收回其 hub 访问权限，若无法撤销仍会在本机退出登录。之后需要重新配对才能使用。服务端默认使用明文 HTTP，请仅在局域网或 VPN 中使用。 | 断开会退出当前浏览器；当当前浏览器有独立 token 且 Persona 服务器确认撤销时，通常会一并收回其 Persona 服务器访问权限，若无法撤销仍会在本机退出登录。之后需要重新配对才能使用。Persona 服务器默认使用明文 HTTP，请仅在局域网或 VPN 中使用。 |
|  | ja | 切断するとこのブラウザーがサインアウトします。このブラウザーに専用トークンがありハブが取り消しを確認した場合は、通常そのハブアクセスも取り消されます。取り消せない場合もこの端末ではサインアウトされます。再度使うには再ペアリングが必要です。既定は非暗号化HTTPのため、ローカルネットワークやVPN内でのみ使用してください。 | 切断するとこのブラウザーがサインアウトします。このブラウザーに専用トークンがあり Persona サーバーが取り消しを確認した場合は、通常その Persona サーバーへのアクセスも取り消されます。取り消せない場合もこの端末ではサインアウトされます。再度使うには再ペアリングが必要です。既定は非暗号化HTTPのため、ローカルネットワークやVPN内でのみ使用してください。 |
| `settings.turn_changes_card_unsupported` | en | Update the hub to turn this on. Until then, the card stays off. | Update the Persona server to turn this on. Until then, the card stays off. |
|  | zh-Hans | 更新 hub 后才能打开。在此之前不显示这张卡片。 | 更新 Persona 服务器后才能打开。在此之前不显示这张卡片。 |
|  | ja | ハブを更新するとオンにできます。それまではカードを表示しません。 | Persona サーバーを更新するとオンにできます。それまではカードを表示しません。 |

## Admin console

190 keys, 540 values.

| Key | | Before | After |
|---|---|---|---|
| `admin-api.err_bad_setup_code` | en | The setup code is wrong or expired. Run personad hub admin setup-code on the hub machine for a new one. | The setup code is wrong or expired. Run personad hub admin setup-code on the computer running the Persona server for a new one. |
|  | zh-Hans | 设置码错误或已过期。请在 hub 机器上运行 personad hub admin setup-code 获取新的设置码。 | 设置码错误或已过期。请在运行 Persona 服务器的电脑上执行 personad hub admin setup-code 获取新的设置码。 |
|  | ja | セットアップコードが違うか期限切れです。ハブのマシンでpersonad hub admin setup-codeを実行して新しいコードを取得してください | セットアップコードが違うか期限切れです。Persona サーバーを動かしているコンピューターでpersonad hub admin setup-codeを実行して新しいコードを取得してください |
| `admin-api.err_invalid_kind` | en | This hub version doesn't support this connection type. Update the hub first. | This version of the Persona server doesn't support this connection type. Update the Persona server first. |
|  | zh-Hans | 当前版本的 hub 不支持此连接方式，请先升级 hub。 | 当前版本的 Persona 服务器不支持此连接方式，请先升级 Persona 服务器。 |
|  | ja | このバージョンのハブはこの接続方法に対応していません。先にハブを更新してください | このバージョンの Persona サーバーはこの接続方法に対応していません。先に Persona サーバーを更新してください |
| `admin-api.err_manager_owner_unbound` | en | This assistant isn't bound to a sharing owner yet. Bind it under Hub Admin › Sharing › Sharing owners › Assistants. | This assistant isn't bound to a sharing owner yet. Bind it under Server admin › Sharing › Sharing owners › Assistants. |
| `admin-api.err_mesh_machine_unsupported` | en | Sharing isn't available yet for computers connected through another hub. | Sharing isn't available yet for computers connected through another Persona server. |
|  | zh-Hans | 通过其他 hub 连接的电脑暂不支持分享。 | 通过其他 Persona 服务器连接的电脑暂不支持分享。 |
|  | ja | 別のハブ経由で接続されたコンピューターはまだ共有に対応していません | 別の Persona サーバー経由で接続されたコンピューターはまだ共有に対応していません |
| `admin-api.err_no_markets` | en | This hub can't read extension markets (no database) | This Persona server can't read extension markets (no database) |
|  | zh-Hans | 这台 hub 无法读取扩展市场（未配置数据库） | 这台 Persona 服务器无法读取扩展市场（未配置数据库） |
|  | ja | このハブは拡張機能マーケットを読み込めません（データベースがありません） | この Persona サーバーは拡張機能マーケットを読み込めません（データベースがありません） |
| `admin-api.err_no_plugins` | en | Extensions aren't enabled on this hub | Extensions aren't enabled on this Persona server |
|  | zh-Hans | 这台 hub 未启用扩展功能 | 这台 Persona 服务器未启用扩展功能 |
|  | ja | このハブでは拡張機能が有効になっていません | この Persona サーバーでは拡張機能が有効になっていません |
| `admin-api.err_not_active` | en | Restart the hub before working with this computer | Restart the Persona server before working with this computer |
|  | zh-Hans | 请先重启 hub，再操作这台电脑 | 请先重启 Persona 服务器，再操作这台电脑 |
|  | ja | このコンピューターを操作するにはハブを再起動してください | このコンピューターを操作するには Persona サーバーを再起動してください |
| `admin-api.err_not_implemented` | en | This hub version doesn't have this feature yet | This version of the Persona server doesn't have this feature yet |
|  | zh-Hans | 当前版本的 hub 暂不支持此功能 | 当前版本的 Persona 服务器暂不支持此功能 |
|  | ja | このバージョンのハブにはまだこの機能がありません | このバージョンの Persona サーバーにはまだこの機能がありません |
| `admin-api.err_not_in_group` | en | This hub is no longer in the group. Try refreshing. | This server is no longer in the group. Try refreshing. |
|  | zh-Hans | 这台 hub 已不在组内，请刷新页面重试。 | 这台服务器已不在组内，请刷新页面重试。 |
|  | ja | このハブはグループから外れています。再読み込みしてください | このサーバーはグループから外れています。再読み込みしてください |
| `admin-api.err_not_service` | en | This computer isn't connected with "Hub connects" | This computer isn't connected with "Server connects" |
|  | zh-Hans | 这台电脑不是通过「hub 主动连接」接入的 | 这台电脑不是通过「服务器主动连接」接入的 |
|  | ja | このコンピューターは「ハブから接続」で接続されていません | このコンピューターは「サーバーから接続」で接続されていません |
| `admin-api.err_not_supervised` | en | This hub isn't managed by systemd or Docker. Restart it on the hub machine. | This Persona server isn't managed by systemd or Docker. Restart it on the computer running the Persona server. |
|  | zh-Hans | 此 hub 未由 systemd 或 Docker 托管，请前往 hub 机器手动重启。 | 此 Persona 服务器未由 systemd 或 Docker 托管，请前往运行 Persona 服务器的电脑手动重启。 |
|  | ja | このハブはsystemdやDockerで管理されていません。ハブのマシンで手動で再起動してください | この Persona サーバーはsystemdやDockerで管理されていません。Persona サーバーを動かしているコンピューターで手動で再起動してください |
| `admin-api.err_setup_local_only` | en | First-time setup only works from the hub's local network | First-time setup only works from the Persona server's local network |
|  | zh-Hans | 首次设置仅支持在 hub 所在的局域网内进行。 | 首次设置仅支持在 Persona 服务器所在的局域网内进行。 |
|  | ja | 初回設定はハブと同じローカルネットワークからのみ行えます | 初回設定は Persona サーバーと同じローカルネットワークからのみ行えます |
| `admin-api.err_ssh_unsupported` | en | Tailcat computers cannot be added here. Choose “Computer connects” or “Hub connects” to use Persona Link. | Tailcat computers cannot be added here. Choose “Computer connects” or “Server connects” to use Persona Link. |
|  | zh-Hans | 此处无法添加 Tailcat 电脑。若要使用 Persona Link，请选择「电脑主动连接」或「hub 主动连接」。 | 此处无法添加 Tailcat 电脑。若要使用 Persona Link，请选择「电脑主动连接」或「服务器主动连接」。 |
|  | ja | ここでは Tailcat のコンピューターを追加できません。Persona Link を使うには「コンピューターから接続」か「Hub から接続」を選んでください。 | ここでは Tailcat のコンピューターを追加できません。Persona Link を使うには「コンピューターから接続」か「サーバーから接続」を選んでください。 |
| `admin-api.err_widen_cli_only` | en | Widening access only works from the command line or deploy script on the hub machine | Widening access only works from the command line or deploy script on the computer running the Persona server |
|  | zh-Hans | 放宽访问范围仅支持在 hub 机器上通过命令行或部署脚本操作。 | 放宽访问范围仅支持在运行 Persona 服务器的电脑上通过命令行或部署脚本操作。 |
|  | ja | アクセス範囲を広げるには、ハブのマシンでコマンドラインかデプロイスクリプトを使ってください | アクセス範囲を広げるには、Persona サーバーを動かしているコンピューターでコマンドラインかデプロイスクリプトを使ってください |
| `admin-api.hub_unreachable` | en | Can't reach the hub | Can't reach the Persona server |
|  | zh-Hans | 无法连接到 hub | 无法连接到 Persona 服务器 |
|  | ja | ハブに接続できません | Persona サーバーに接続できません |
| `admin-logic.access_lan_detail` | en | This machine, plus private addresses on the hub's subnet and security.trusted_cidrs. | This machine, plus private addresses on the Persona server's subnet and security.trusted_cidrs. |
|  | zh-Hans | 允许本机、与 hub 处于同一网段的私网地址，以及 security.trusted_cidrs 中配置的网段访问。 | 允许本机、与 Persona 服务器处于同一网段的私网地址，以及 security.trusted_cidrs 中配置的网段访问。 |
|  | ja | このマシンに加え、ハブと同じサブネットのプライベートアドレスとsecurity.trusted_cidrs。 | このマシンに加え、Persona サーバーと同じサブネットのプライベートアドレスとsecurity.trusted_cidrs。 |
| `admin-logic.access_loopback_detail` | en | Opens only on the hub machine (127.0.0.1). In Docker, that means only from inside the container. | Opens only on the computer running the Persona server (127.0.0.1). In Docker, that means only from inside the container. |
|  | zh-Hans | 仅允许在 hub 机器本机打开（127.0.0.1）。在 Docker 环境下，这意味着只能从容器内部访问。 | 仅允许在运行 Persona 服务器的电脑本机打开（127.0.0.1）。在 Docker 环境下，这意味着只能从容器内部访问。 |
|  | ja | ハブのマシン上でのみ開けます（127.0.0.1）。Dockerではコンテナ内からのみ使えます。 | Persona サーバーを動かしているコンピューター上でのみ開けます（127.0.0.1）。Dockerではコンテナ内からのみ使えます。 |
| `admin-logic.ext_incompatible` | en | Not supported on this hub | Not supported on this Persona server |
|  | zh-Hans | 此 hub 不支持 | 此 Persona 服务器不支持 |
|  | ja | このハブでは使えません | この Persona サーバーでは使えません |
| `admin-logic.kind_hub` | en | Via member hub | Via member server |
|  | zh-Hans | 经由成员 hub | 经由成员服务器 |
|  | ja | メンバーハブ経由 | メンバーサーバー経由 |
| `admin-logic.kind_service` | en | Hub connects | Server connects |
|  | zh-Hans | hub 主动连接 | 服务器主动连接 |
|  | ja | ハブから接続 | サーバーから接続 |
| `admin-logic.member_detail` | en | Manage devices, linked hubs and more on the primary hub's admin page. | Manage devices, linked servers and more on the primary server's admin page. |
|  | zh-Hans | 设备、互联等设置请前往中心 hub 的管理界面操作。 | 设备、互联等设置请前往中心服务器的管理界面操作。 |
|  | ja | デバイスやハブ連携などはメインハブの管理画面で設定します。 | デバイスやサーバー連携などはメインサーバーの管理画面で設定します。 |
| `admin-logic.member_detail_offline` | en | Manage devices, linked hubs and more on the primary hub's admin page. The primary hub can't be reached right now, so apps connecting here will be told so. If it doesn't come back, make this hub the primary in Linked hubs. | Manage devices, linked servers and more on the primary server's admin page. The primary server can't be reached right now, so apps connecting here will be told so. If it doesn't come back, make this Persona server the primary in Linked servers. |
|  | zh-Hans | 设备、互联等设置请前往中心 hub 的管理界面操作。当前无法连接到中心 hub，在此期间连接到此处的 App 会收到中心不可达提示；若中心 hub 无法恢复，你可以在「互联」中将这台 hub 设为中心。 | 设备、互联等设置请前往中心服务器的管理界面操作。当前无法连接到中心服务器，在此期间连接到此处的 App 会收到中心不可达提示；若中心服务器无法恢复，你可以在「互联」中将这台 Persona 服务器设为中心。 |
|  | ja | デバイスやハブ連携などはメインハブの管理画面で設定します。現在メインハブに接続できないため、ここに接続するアプリにはその旨が表示されます。復帰しない場合は「ハブ連携」でこのハブをメインハブにできます。 | デバイスやサーバー連携などはメインサーバーの管理画面で設定します。現在メインサーバーに接続できないため、ここに接続するアプリにはその旨が表示されます。復帰しない場合は「サーバー連携」でこの Persona サーバーをメインサーバーにできます。 |
| `admin-logic.member_title` | en | This hub is a member of a group run by the primary hub "{name}" | This Persona server is a member of a group run by the primary server "{name}" |
|  | zh-Hans | 这台 hub 为组成员，由中心 hub「{name}」统一管理 | 这台 Persona 服务器为组成员，由中心服务器「{name}」统一管理 |
|  | ja | このハブはグループのメンバーです。グループはメインハブ「{name}」が管理しています | この Persona サーバーはグループのメンバーです。グループはメインサーバー「{name}」が管理しています |
| `admin-logic.peer_refused` | en | The other hub disconnected or no longer accepts this hub's credentials | The other server disconnected or no longer accepts this server's credentials |
|  | zh-Hans | 对方已断开连接，或不再认可此 hub 的凭据 | 对方已断开连接，或不再认可此服务器的凭据 |
|  | ja | 相手のハブが切断したか、このハブの認証情報を受け付けていません | 相手のサーバーが切断したか、このサーバーの認証情報を受け付けていません |
| `admin-logic.restart_change` | en | Some changes take effect after a hub restart | Some changes take effect after the Persona server restarts |
|  | zh-Hans | 有更改将在重启 hub 后生效 | 有更改将在重启 Persona 服务器后生效 |
|  | ja | ハブの再起動後に反映される変更があります | Persona サーバーの再起動後に反映される変更があります |
| `admin-logic.restart_changes_one` | en | {count} change takes effect after a hub restart | {count} change takes effect after the Persona server restarts |
| `admin-logic.restart_changes_other` | en | {count} changes take effect after a hub restart | {count} changes take effect after the Persona server restarts |
|  | zh-Hans | 有 {count} 项更改将在重启 hub 后生效 | 有 {count} 项更改将在重启 Persona 服务器后生效 |
|  | ja | {count}件の変更はハブの再起動後に反映されます | {count}件の変更は Persona サーバーの再起動後に反映されます |
| `admin-logic.source_absolute` | en | Use an absolute path on the hub machine | Use an absolute path on the computer running the Persona server |
|  | zh-Hans | 请填写 hub 机器上的绝对路径 | 请填写运行 Persona 服务器的电脑上的绝对路径 |
|  | ja | ハブのマシン上の絶対パスを入力してください | Persona サーバーを動かしているコンピューター上の絶対パスを入力してください |
| `admin-logic.source_unknown` | en | Use a path on the hub machine, an https link with a sha256, or remote: | Use a path on the computer running the Persona server, an https link with a sha256, or remote: |
|  | zh-Hans | 请填写 hub 机器上的路径、附带 sha256 的 https 链接，或 remote: 地址 | 请填写运行 Persona 服务器的电脑上的路径、附带 sha256 的 https 链接，或 remote: 地址 |
|  | ja | ハブのマシン上のパス、sha256付きのhttpsリンク、またはremote:を入力してください | Persona サーバーを動かしているコンピューター上のパス、sha256付きのhttpsリンク、またはremote:を入力してください |
| `admin-logic.this_hub` | en | This hub | This Persona server |
|  | zh-Hans | 这台 hub | 这台 Persona 服务器 |
|  | ja | このハブ | この Persona サーバー |
| `admin-nav.peers` | en | Linked hubs | Linked servers |
|  | ja | ハブ連携 | サーバー連携 |
| `admin-pages-auth.code_from_command` | en | Running {command} on the hub machine | Run {command} on the computer running the Persona server |
|  | zh-Hans | 在 hub 机器上运行 {command} | 在运行 Persona 服务器的电脑上执行 {command} |
|  | ja | ハブのマシンで{command}を実行 | Persona サーバーを動かしているコンピューターで{command}を実行 |
| `admin-pages-auth.code_from_logs` | en | The hub's startup log has it too: {systemd} for the background service (it keeps its old name), {docker} for Docker | The Persona server's startup log has it too: {systemd} for the background service (it keeps its old name), {docker} for Docker |
|  | zh-Hans | 查看 hub 启动日志：后台服务（服务名沿用旧名）运行 {systemd}，Docker 部署运行 {docker} | 查看 Persona 服务器的启动日志：后台服务（服务名沿用旧名）运行 {systemd}，Docker 部署运行 {docker} |
|  | ja | ハブの起動ログにもあります：常駐サービス（サービス名は旧名のまま）は{systemd}、Dockerは{docker} | Persona サーバーの起動ログにもあります：常駐サービス（サービス名は旧名のまま）は{systemd}、Dockerは{docker} |
| `admin-pages-auth.code_intro` | en | Setting the first password takes a one-time setup code, to confirm it's someone who can work on the hub machine. It's valid for 10 minutes and works once. Get it from any of these: | Setting the first password takes a one-time setup code, to confirm it's someone who can work on the computer running the Persona server. It's valid for 10 minutes and works once. Get it from any of these: |
|  | zh-Hans | 首次设置密码需要输入一次性设置码，以确认操作者拥有 hub 机器的访问权限。设置码有效期为 10 分钟且仅可使用一次，你可以通过以下任一方式获取： | 首次设置密码需要输入一次性设置码，以确认操作者拥有运行 Persona 服务器的电脑的访问权限。设置码有效期为 10 分钟且仅可使用一次，你可以通过以下任一方式获取： |
|  | ja | 最初のパスワード設定には、ハブのマシンを操作できる人であることを確かめるため、ワンタイムのセットアップコードが必要です。有効期間は10分で、1回使うと無効になります。次のいずれかで取得できます： | 最初のパスワード設定には、Persona サーバーを動かしているコンピューターを操作できる人であることを確かめるため、ワンタイムのセットアップコードが必要です。有効期間は10分で、1回使うと無効になります。次のいずれかで取得できます： |
| `admin-pages-auth.forgot` | en | Forgot it? Run {command} on the hub machine. | Forgot it? Run {command} on the computer running the Persona server. |
|  | zh-Hans | 忘记密码？请在 hub 机器上运行 {command}。 | 忘记密码？请在运行 Persona 服务器的电脑上执行 {command}。 |
|  | ja | パスワードを忘れた場合：ハブのマシンで{command}を実行してください。 | パスワードを忘れた場合：Persona サーバーを動かしているコンピューターで{command}を実行してください。 |
| `admin-pages-auth.forgot_later` | en | If you forget it, run {command} on the hub machine. | If you forget it, run {command} on the computer running the Persona server. |
|  | zh-Hans | 如果日后忘记密码，可在 hub 机器上运行 {command} 重置。 | 如果日后忘记密码，可在运行 Persona 服务器的电脑上执行 {command} 重置。 |
|  | ja | パスワードを忘れたときは、ハブのマシンで{command}を実行してください。 | パスワードを忘れたときは、Persona サーバーを動かしているコンピューターで{command}を実行してください。 |
| `admin-pages-auth.login_title` | en | Sign in to hub admin | Sign in to server admin |
|  | zh-Hans | 登录 hub 管理 | 登录服务器管理 |
|  | ja | ハブ管理にサインイン | サーバー管理にサインイン |
| `admin-pages-auth.no_password_subtitle` | en | So no one else can claim it first, the password can only be set the first time from the hub's local network. | So no one else can claim it first, the password can only be set the first time from the Persona server's local network. |
|  | zh-Hans | 为防止他人抢先设置，首次设置管理员密码仅支持在 hub 所在的局域网内进行。 | 为防止他人抢先设置，首次设置管理员密码仅支持在 Persona 服务器所在的局域网内进行。 |
|  | ja | ほかの人に先に設定されないよう、初回のパスワード設定はハブと同じローカルネットワークからのみ行えます。 | ほかの人に先に設定されないよう、初回のパスワード設定は Persona サーバーと同じローカルネットワークからのみ行えます。 |
| `admin-pages-auth.open_on_lan` | en | Open this page on a computer or phone on the same local network as the hub, or | Open this page on a computer or phone on the same local network as the Persona server, or |
|  | zh-Hans | 使用与 hub 处于同一局域网的电脑或手机打开此页面； | 使用与 Persona 服务器处于同一局域网的电脑或手机打开此页面； |
|  | ja | ハブと同じローカルネットワークのコンピューターかスマートフォンでこのページを開く | Persona サーバーと同じローカルネットワークのコンピューターかスマートフォンでこのページを開く |
| `admin-pages-auth.run_reset` | en | Run {command} on the hub machine to set the password directly. | Run {command} on the computer running the Persona server to set the password directly. |
|  | zh-Hans | 或在 hub 机器上运行 {command} 直接设置密码。 | 或在运行 Persona 服务器的电脑上执行 {command} 直接设置密码。 |
|  | ja | ハブのマシンで{command}を実行してパスワードを直接設定する | Persona サーバーを動かしているコンピューターで{command}を実行してパスワードを直接設定する |
| `admin-pages-devices.managed_by_named` | en | Devices are managed by the primary hub "{name}" | Devices are managed by the primary server "{name}" |
|  | zh-Hans | 设备由中心 hub「{name}」管理 | 设备由中心服务器「{name}」管理 |
|  | ja | デバイスはメインハブ「{name}」が管理しています | デバイスはメインサーバー「{name}」が管理しています |
| `admin-pages-devices.managed_by_primary` | en | Devices are managed by the primary hub | Devices are managed by the primary server |
|  | zh-Hans | 设备由中心 hub 管理 | 设备由中心服务器管理 |
|  | ja | デバイスはメインハブが管理しています | デバイスはメインサーバーが管理しています |
| `admin-pages-devices.member_detail` | en | This hub is a member of a group. The primary hub manages credentials and sharing enrollment for phones, watches and browsers; devices already paired here don't need to pair again. To pair a new phone, allow sharing, or revoke a device, go to the primary hub's admin page. | This Persona server is a member of a group. The primary server manages credentials and sharing enrollment for phones, watches and browsers; devices already paired here don't need to pair again. To pair a new phone, allow sharing, or revoke a device, go to the primary server's admin page. |
|  | zh-Hans | 这台 hub 为组成员。手机、手表和浏览器的凭据与分享所有者登记均由中心 hub 统一管理，已在此配对的设备无需重新配对。如需配对新手机、允许分享或撤销设备，请前往中心 hub 的管理界面。 | 这台 Persona 服务器为组成员。手机、手表和浏览器的凭据与分享所有者登记均由中心服务器统一管理，已在此配对的设备无需重新配对。如需配对新手机、允许分享或撤销设备，请前往中心服务器的管理界面。 |
|  | ja | このハブはグループのメンバーです。スマートフォン、ウォッチ、ブラウザの認証情報と共有所有者の登録はメインハブが一括管理しており、このハブにペアリング済みのデバイスはペアリングし直す必要はありません。新しいスマートフォンのペアリング、共有の許可、デバイスの取り消しは、メインハブの管理画面で行ってください。 | この Persona サーバーはグループのメンバーです。スマートフォン、ウォッチ、ブラウザの認証情報と共有所有者の登録はメインサーバーが一括管理しており、この Persona サーバーにペアリング済みのデバイスはペアリングし直す必要はありません。新しいスマートフォンのペアリング、共有の許可、デバイスの取り消しは、メインサーバーの管理画面で行ってください。 |
| `admin-pages-devices.sharing_owner_label_hint` | en | Used in Hub Admin to tell sharing owners apart. | Used in Server admin to tell sharing owners apart. |
| `admin-pages-devices.sharing_reason_other_authority` | en | This credential belongs to another primary hub and can't be enrolled here. | This credential belongs to another primary server and can't be enrolled here. |
|  | zh-Hans | 此凭据已归属到其他中心 hub，不能在此登记。 | 此凭据已归属到其他中心服务器，不能在此登记。 |
|  | ja | この認証情報は別のメインハブに紐付いているため、ここでは登録できません。 | この認証情報は別のメインサーバーに紐付いているため、ここでは登録できません。 |
| `admin-pages-devices.sharing_reason_peer` | en | Peer hub credentials can't be enrolled for sharing. | Credentials for linked Persona servers can't be enrolled for sharing. |
|  | zh-Hans | 节点互联凭据不能登记为分享所有者。 | 互联 Persona 服务器的凭据不能登记为分享所有者。 |
|  | ja | ピアハブの認証情報は共有所有者として登録できません。 | 連携している Persona サーバーの認証情報は共有所有者として登録できません。 |
| `admin-pages-devices.sharing_unavailable_notice` | en | Sharing enrollment isn't available on this hub right now. Check that the hub database is initialized. | Sharing enrollment isn't available on this Persona server right now. Check that the Persona server's database is initialized. |
|  | zh-Hans | 当前 hub 暂不可用分享所有者登记，请确认 hub 已连接数据库并完成初始化。 | 当前 Persona 服务器暂不可用分享所有者登记，请确认 Persona 服务器已连接数据库并完成初始化。 |
|  | ja | このハブでは現在、共有所有者の登録を利用できません。ハブのデータベースが初期化されているか確認してください。 | この Persona サーバーでは現在、共有所有者の登録を利用できません。Persona サーバーのデータベースが初期化されているか確認してください。 |
| `admin-pages-devices.subtitle` | en | Every credential the hub has issued: phones, watches, browsers and Persona Link on your computers. Revoke whichever one you lose; the rest keep working. | Every credential the Persona server has issued: phones, watches, browsers and Persona Link on your computers. Revoke whichever one you lose; the rest keep working. |
|  | zh-Hans | 此处列出 hub 签发的所有设备凭据，包括手机、手表、浏览器以及电脑上的 Persona Link。如某台设备遗失，可单独撤销其凭据，其余设备不受影响。 | 此处列出 Persona 服务器签发的所有设备凭据，包括手机、手表、浏览器以及电脑上的 Persona Link。如某台设备遗失，可单独撤销其凭据，其余设备不受影响。 |
|  | ja | ハブが発行したすべての認証情報です：スマートフォン、ウォッチ、ブラウザ、コンピューター上のPersona Link。紛失したものだけ取り消せば、ほかには影響しません。 | Persona サーバーが発行したすべての認証情報です：スマートフォン、ウォッチ、ブラウザ、コンピューター上のPersona Link。紛失したものだけ取り消せば、ほかには影響しません。 |
| `admin-pages-extensionmarket.catalog_footer` | en | Installing an extension runs a new program on the hub machine. Install shows what it can do first and installs only once you agree; packages are checked against the market's sha256. Upgrade, roll back or uninstall market extensions in the list above. | Installing an extension runs a new program on the computer running the Persona server. Install shows what it can do first and installs only once you agree; packages are checked against the market's sha256. Upgrade, roll back or uninstall market extensions in the list above. |
|  | zh-Hans | 安装扩展会在 hub 机器上运行新的程序。点击「安装」后会先展示其所需权限，经你同意后才会继续安装，同时会按市场提供的 sha256 校验安装包完整性。已从市场安装的扩展可在上方列表中升级、回滚或卸载。 | 安装扩展会在运行 Persona 服务器的电脑上启动新的程序。点击「安装」后会先展示其所需权限，经你同意后才会继续安装，同时会按市场提供的 sha256 校验安装包完整性。已从市场安装的扩展可在上方列表中升级、回滚或卸载。 |
|  | ja | 拡張機能をインストールすると、ハブのマシンで新しいプログラムが動きます。「インストール」を押すと先にできることが表示され、同意した場合だけインストールされます。パッケージはマーケットに記載されたsha256で検証されます。マーケットからインストールした拡張機能のアップグレード、ロールバック、アンインストールは上の一覧で行います。 | 拡張機能をインストールすると、Persona サーバーを動かしているコンピューターで新しいプログラムが動きます。「インストール」を押すと先にできることが表示され、同意した場合だけインストールされます。パッケージはマーケットに記載されたsha256で検証されます。マーケットからインストールした拡張機能のアップグレード、ロールバック、アンインストールは上の一覧で行います。 |
| `admin-pages-extensionmarket.markets_footer` | en | A market is an index of extensions (persona-extensions.json) published by a website or a git / GitHub repository. A GitHub market can take a read-only token: private repos need one to be read, and public repos get a higher rate limit so they're less likely to be throttled. The token is stored encrypted on the hub, sent only to that market and never shown again. git: markets use the hub machine's own SSH credentials. Removing a market doesn't affect extensions installed from it. | A market is an index of extensions (persona-extensions.json) published by a website or a git / GitHub repository. A GitHub market can take a read-only token: private repos need one to be read, and public repos get a higher rate limit so they're less likely to be throttled. The token is stored encrypted on the Persona server, sent only to that market and never shown again. git: markets use the SSH credentials of the computer running the Persona server. Removing a market doesn't affect extensions installed from it. |
|  | zh-Hans | 扩展市场是由网站或 git / GitHub 仓库发布的扩展索引（persona-extensions.json）。GitHub 市场支持填写只读 token：私有仓库必须配置才能读取，公开仓库配置后可获得更高的请求额度，降低被限流的风险。token 会加密保存在 hub 上，仅发送给对应的市场且保存后不再显示。git: 市场使用 hub 机器自身的 SSH 凭据。移除市场不会影响已通过它安装的扩展。 | 扩展市场是由网站或 git / GitHub 仓库发布的扩展索引（persona-extensions.json）。GitHub 市场支持填写只读 token：私有仓库必须配置才能读取，公开仓库配置后可获得更高的请求额度，降低被限流的风险。token 会加密保存在 Persona 服务器上，仅发送给对应的市场且保存后不再显示。git: 市场使用运行 Persona 服务器的电脑自身的 SSH 凭据。移除市场不会影响已通过它安装的扩展。 |
|  | ja | マーケットは、Webサイトやgit / GitHubリポジトリが公開する拡張機能のインデックス（persona-extensions.json）です。GitHubマーケットには読み取り専用のトークンを設定できます。非公開リポジトリはトークンがないと読み込めず、公開リポジトリでもレート制限にかかりにくくなります。トークンはハブに暗号化して保存され、そのマーケットにだけ送られ、設定後は表示されません。git:のマーケットはハブのマシン自身のSSH認証情報を使います。マーケットを削除しても、そこからインストールした拡張機能には影響しません。 | マーケットは、Webサイトやgit / GitHubリポジトリが公開する拡張機能のインデックス（persona-extensions.json）です。GitHubマーケットには読み取り専用のトークンを設定できます。非公開リポジトリはトークンがないと読み込めず、公開リポジトリでもレート制限にかかりにくくなります。トークンは Persona サーバーに暗号化して保存され、そのマーケットにだけ送られ、設定後は表示されません。git:のマーケットは Persona サーバーを動かしているコンピューター自身のSSH認証情報を使います。マーケットを削除しても、そこからインストールした拡張機能には影響しません。 |
| `admin-pages-extensionmarket.no_markets_detail` | en | Add an https address, {github} or {git}. Once the hub reads its index, you can browse and install its extensions here. | Add an https address, {github} or {git}. Once the Persona server reads its index, you can browse and install its extensions here. |
|  | zh-Hans | 添加 https 地址、{github} 或 {git} 仓库后，待 hub 读取其索引，你就可以在这里浏览并安装其中的扩展。 | 添加 https 地址、{github} 或 {git} 仓库后，待 Persona 服务器读取其索引，你就可以在这里浏览并安装其中的扩展。 |
|  | ja | httpsアドレス、{github}、または{git}を入力してください。ハブがインデックスを読み込むと、ここで拡張機能を閲覧・インストールできます。 | httpsアドレス、{github}、または{git}を入力してください。Persona サーバーがインデックスを読み込むと、ここで拡張機能を閲覧・インストールできます。 |
| `admin-pages-extensionmarket.token_git_hint` | en | git: markets are read with the hub machine's own SSH credentials and take no token. | git: markets are read with the SSH credentials of the computer running the Persona server and take no token. |
|  | zh-Hans | git: 市场使用 hub 机器自身的 SSH 凭据读取，无需填写 token。 | git: 市场使用运行 Persona 服务器的电脑自身的 SSH 凭据读取，无需填写 token。 |
|  | ja | git:のマーケットはハブのマシン自身のSSH認証情報で読み込むため、トークンは使いません。 | git:のマーケットは Persona サーバーを動かしているコンピューター自身のSSH認証情報で読み込むため、トークンは使いません。 |
| `admin-pages-extensionmarket.token_hint` | en | For GitHub, use a read-only fine-grained token: for a private repo, give it Contents read access; for a public repo, choose Public repositories with no permissions, which raises the limit from 60 reads an hour to 5,000. It's stored encrypted on the hub and never shown again. | For GitHub, use a read-only fine-grained token: for a private repo, give it Contents read access; for a public repo, choose Public repositories with no permissions, which raises the limit from 60 reads an hour to 5,000. It's stored encrypted on the Persona server and never shown again. |
|  | zh-Hans | GitHub 请使用只读 fine-grained token：私有仓库需授予 Contents 读取权限；公开仓库选择 Public repositories 且无需勾选权限，可将额度从每小时 60 次提升至 5,000 次。token 会加密保存在 hub 上，保存后不再显示。 | GitHub 请使用只读 fine-grained token：私有仓库需授予 Contents 读取权限；公开仓库选择 Public repositories 且无需勾选权限，可将额度从每小时 60 次提升至 5,000 次。token 会加密保存在 Persona 服务器上，保存后不再显示。 |
|  | ja | GitHubでは読み取り専用のfine-grained tokenを使います。非公開リポジトリはContentsの読み取り権限を、公開リポジトリはPublic repositoriesを選び権限を付けずに設定すると、1時間60回の上限が5,000回になります。ハブに暗号化して保存され、設定後は表示されません。 | GitHubでは読み取り専用のfine-grained tokenを使います。非公開リポジトリはContentsの読み取り権限を、公開リポジトリはPublic repositoriesを選び権限を付けずに設定すると、1時間60回の上限が5,000回になります。Persona サーバーに暗号化して保存され、設定後は表示されません。 |
| `admin-pages-extensionmarket.token_save_hint` | en | After saving, the hub reads the index again with it. | After saving, the Persona server reads the index again with it. |
|  | zh-Hans | 保存后，hub 会使用新 token 重新读取市场索引。 | 保存后，Persona 服务器会使用新 token 重新读取市场索引。 |
|  | ja | 保存後、ハブはこのトークンでインデックスを再読み込みします。 | 保存後、Persona サーバーはこのトークンでインデックスを再読み込みします。 |
| `admin-pages-extensionrunning.logs_footer` | en | Keeps the latest 2,000 lines per extension, cleared when the hub restarts. Anything that looks like a secret is replaced with *** before it's stored. | Keeps the latest 2,000 lines per extension, cleared when the Persona server restarts. Anything that looks like a secret is replaced with *** before it's stored. |
|  | zh-Hans | 每个扩展最多保留最近 2,000 行日志，hub 重启后会清空。疑似密钥的敏感内容会在存储前自动替换为 ***。 | 每个扩展最多保留最近 2,000 行日志，Persona 服务器重启后会清空。疑似密钥的敏感内容会在存储前自动替换为 ***。 |
|  | ja | 拡張機能ごとに直近2,000行を保持し、ハブの再起動で消去されます。シークレットらしき内容は保存前に***に置き換えられます。 | 拡張機能ごとに直近2,000行を保持し、Persona サーバーの再起動で消去されます。シークレットらしき内容は保存前に***に置き換えられます。 |
| `admin-pages-extensionrunning.no_logs` | en | No logs yet. What the extension writes to stderr and what the hub says about it show up here. | No logs yet. What the extension writes to stderr and what the Persona server says about it show up here. |
|  | zh-Hans | 暂无日志。扩展输出到 stderr 的内容以及 hub 记录的相关事件都会显示在此处。 | 暂无日志。扩展输出到 stderr 的内容以及 Persona 服务器记录的相关事件都会显示在此处。 |
|  | ja | ログはまだありません。拡張機能がstderrに書いた内容と、ハブによるこの拡張機能についての記録がここに表示されます。 | ログはまだありません。拡張機能がstderrに書いた内容と、Persona サーバーによるこの拡張機能についての記録がここに表示されます。 |
| `admin-pages-extensions.empty_detail` | en | Extensions can come from a folder or package on the hub machine, an https link with a sha256, an extension running elsewhere (socket), or an upload here. | Extensions can come from a folder or package on the computer running the Persona server, an https link with a sha256, an extension running elsewhere (socket), or an upload here. |
|  | zh-Hans | 支持从 hub 机器上的目录或安装包、附带 sha256 的 https 链接、独立运行的外部扩展（socket）添加，或直接在此上传安装包。 | 支持从运行 Persona 服务器的电脑上的目录或安装包、附带 sha256 的 https 链接、独立运行的外部扩展（socket）添加，或直接在此上传安装包。 |
|  | ja | 拡張機能は、ハブのマシン上のフォルダーやパッケージ、sha256付きのhttpsリンク、別の場所で動く拡張機能（socket）から追加できるほか、ここからアップロードもできます。 | 拡張機能は、Persona サーバーを動かしているコンピューター上のフォルダーやパッケージ、sha256付きのhttpsリンク、別の場所で動く拡張機能（socket）から追加できるほか、ここからアップロードもできます。 |
| `admin-pages-extensions.no_db_detail` | en | Built-in extensions and those in manager.json still work. Installing, upgrading and uninstalling need the hub connected to Postgres. | Built-in extensions and those in manager.json still work. Installing, upgrading and uninstalling need the Persona server connected to Postgres. |
|  | zh-Hans | 内置扩展和 manager.json 中配置的扩展仍可正常使用；安装、升级和卸载扩展需要 hub 连接到 Postgres 数据库。 | 内置扩展和 manager.json 中配置的扩展仍可正常使用；安装、升级和卸载扩展需要 Persona 服务器连接到 Postgres 数据库。 |
|  | ja | 内蔵の拡張機能とmanager.jsonの拡張機能は通常どおり使えます。インストール、アップグレード、アンインストールにはハブがPostgresに接続している必要があります。 | 内蔵の拡張機能とmanager.jsonの拡張機能は通常どおり使えます。インストール、アップグレード、アンインストールには Persona サーバーがPostgresに接続している必要があります。 |
| `admin-pages-extensions.no_db_title` | en | This hub has no database, so extensions can't be installed | This Persona server has no database, so extensions can't be installed |
|  | zh-Hans | 这台 hub 未配置数据库，无法安装扩展 | 这台 Persona 服务器未配置数据库，无法安装扩展 |
|  | ja | このハブにはデータベースがないため、拡張機能をインストールできません | この Persona サーバーにはデータベースがないため、拡張機能をインストールできません |
| `admin-pages-extensions.path_hint` | en | A folder on the hub machine (copied in, so later changes to it don't affect the installed one), or a .tar.gz / .zip package. | A folder on the computer running the Persona server (copied in, so later changes to it don't affect the installed one), or a .tar.gz / .zip package. |
|  | zh-Hans | 填写 hub 机器上的目录路径（系统会复制一份副本，后续修改原目录不会影响已安装的扩展），或 .tar.gz / .zip 安装包路径。 | 填写运行 Persona 服务器的电脑上的目录路径（系统会复制一份副本，后续修改原目录不会影响已安装的扩展），或 .tar.gz / .zip 安装包路径。 |
|  | ja | ハブのマシン上のフォルダー（コピーして取り込むため、元のフォルダーを後で変更してもインストール済みのものには影響しません）、または.tar.gz / .zipパッケージ。 | Persona サーバーを動かしているコンピューター上のフォルダー（コピーして取り込むため、元のフォルダーを後で変更してもインストール済みのものには影響しません）、または.tar.gz / .zipパッケージ。 |
| `admin-pages-extensions.remote_hint` | en | The extension runs elsewhere and connects through a unix socket on the hub machine. No files are copied; the manifest comes from the extension. | The extension runs elsewhere and connects through a unix socket on the computer running the Persona server. No files are copied; the manifest comes from the extension. |
|  | zh-Hans | 扩展在外部独立运行，通过 hub 机器上的 Unix socket 接入。不会复制文件，扩展清单将直接从该扩展获取。 | 扩展在外部独立运行，通过运行 Persona 服务器的电脑上的 Unix socket 接入。不会复制文件，扩展清单将直接从该扩展获取。 |
|  | ja | 拡張機能は別の場所で動き、ハブのマシン上のunix socket経由で接続します。ファイルはコピーせず、マニフェストは拡張機能から取得します。 | 拡張機能は別の場所で動き、Persona サーバーを動かしているコンピューター上のunix socket経由で接続します。ファイルはコピーせず、マニフェストは拡張機能から取得します。 |
| `admin-pages-extensions.sandbox_off_body` | en | Without it, the extension can read and write every file the hub user can, and reach any address. | Without it, the extension can read and write every file the user account running the Persona server can, and reach any address. |
|  | zh-Hans | 关闭沙箱后，该扩展可以读写 hub 系统用户有权限访问的所有文件，并连接任意网络地址。 | 关闭沙箱后，该扩展可以读写运行 Persona 服务器的系统用户有权限访问的所有文件，并连接任意网络地址。 |
|  | ja | オフにすると、ハブのユーザーが読み書きできるすべてのファイルを読み書きでき、どのアドレスにも接続できます。 | オフにすると、Persona サーバーを動かしているユーザーが読み書きできるすべてのファイルを読み書きでき、どのアドレスにも接続できます。 |
| `admin-pages-extensions.sandbox_off_note` | en | Sandbox off: {name} can reach any address and read and write the hub user's files. | Sandbox off: {name} can reach any address and read and write the files of the user account running the Persona server. |
|  | zh-Hans | 沙箱已关闭：{name} 可以访问任意网络地址，并读写 hub 系统用户有权限访问的所有文件。 | 沙箱已关闭：{name} 可以访问任意网络地址，并读写运行 Persona 服务器的系统用户有权限访问的所有文件。 |
|  | ja | サンドボックスはオフです：{name}はどのアドレスにも接続でき、ハブのユーザーのファイルを読み書きできます。 | サンドボックスはオフです：{name}はどのアドレスにも接続でき、Persona サーバーを動かしているユーザーのファイルを読み書きできます。 |
| `admin-pages-extensions.subtitle` | en | Add capabilities to this hub: connectors, voice and more. Installing an extension runs a new program on the hub machine, so you see what it can do and agree before it's installed. | Add capabilities to this Persona server: connectors, voice and more. Installing an extension runs a new program on the computer running the Persona server, so you see what it can do and agree before it's installed. |
|  | zh-Hans | 为这台 hub 扩展更多能力，如连接器、语音对话等。安装扩展会在 hub 机器上运行新的程序，因此在安装前会先展示其所需权限，经你同意后再继续安装。 | 为这台 Persona 服务器扩展更多能力，如连接器、语音对话等。安装扩展会在运行 Persona 服务器的电脑上启动新的程序，因此在安装前会先展示其所需权限，经你同意后再继续安装。 |
|  | ja | このハブにコネクタや音声などの機能を追加します。拡張機能をインストールすると、ハブのマシンで新しいプログラムが動きます。そのため、できることを確認し、同意してからインストールします。 | この Persona サーバーにコネクタや音声などの機能を追加します。拡張機能をインストールすると、Persona サーバーを動かしているコンピューターで新しいプログラムが動きます。そのため、できることを確認し、同意してからインストールします。 |
| `admin-pages-extensions.unsupported_detail` | en | Update the hub first. Until then, install and manage them with {command} on the hub machine. | Update the Persona server first. Until then, install and manage them with {command} on the computer running the Persona server. |
|  | zh-Hans | 请先升级 hub。在此之前，可在 hub 机器上通过 {command} 安装和管理扩展。 | 请先升级 Persona 服务器。在此之前，可在运行 Persona 服务器的电脑上通过 {command} 安装和管理扩展。 |
|  | ja | 先にハブを新しいバージョンに更新してください。それまではハブのマシンで{command}を使ってインストール・管理します。 | 先に Persona サーバーを新しいバージョンに更新してください。それまでは Persona サーバーを動かしているコンピューターで{command}を使ってインストール・管理します。 |
| `admin-pages-extensions.unsupported_title` | en | This hub can't manage extensions here yet | This Persona server can't manage extensions here yet |
|  | zh-Hans | 这台 hub 暂不支持在此管理扩展 | 这台 Persona 服务器暂不支持在此管理扩展 |
|  | ja | このハブではまだここで拡張機能を管理できません | この Persona サーバーではまだここで拡張機能を管理できません |
| `admin-pages-extensions.upload_hint` | en | .tar.gz, .tgz or .zip, up to {mb} MB. Uploads wait in the hub's staging folder and are deleted if not installed within 10 minutes. | .tar.gz, .tgz or .zip, up to {mb} MB. Uploads wait in the Persona server's staging folder and are deleted if not installed within 10 minutes. |
|  | zh-Hans | 支持 .tar.gz、.tgz 或 .zip 格式，最大 {mb} MB。上传后的文件会暂存在 hub 的临时目录中，若 10 分钟内未安装将自动删除。 | 支持 .tar.gz、.tgz 或 .zip 格式，最大 {mb} MB。上传后的文件会暂存在 Persona 服务器的临时目录中，若 10 分钟内未安装将自动删除。 |
|  | ja | .tar.gz、.tgz、.zip、最大{mb} MB。アップロードしたファイルはハブの一時フォルダーに置かれ、10分以内にインストールしないと削除されます。 | .tar.gz、.tgz、.zip、最大{mb} MB。アップロードしたファイルは Persona サーバーの一時フォルダーに置かれ、10分以内にインストールしないと削除されます。 |
| `admin-pages-extensions.url_hint` | en | https only, ending in #sha256=<64 hex digits>. The hub checks the download and won't install it if it doesn't match. | https only, ending in #sha256=<64 hex digits>. The Persona server checks the download and won't install it if it doesn't match. |
|  | zh-Hans | 仅支持 https 链接，且末尾必须附带 #sha256=<64 位 hex>。hub 下载后会校验完整性，校验失败则不会安装。 | 仅支持 https 链接，且末尾必须附带 #sha256=<64 位 hex>。Persona 服务器下载后会校验完整性，校验失败则不会安装。 |
|  | ja | httpsのみで、末尾に#sha256=<16進64桁>が必要です。ハブはダウンロード後に検証し、一致しなければインストールしません。 | httpsのみで、末尾に#sha256=<16進64桁>が必要です。Persona サーバーはダウンロード後に検証し、一致しなければインストールしません。 |
| `admin-pages-extensions.way_path` | en | On the hub | On the Persona server |
|  | zh-Hans | hub 本机 | Persona 服务器本机 |
|  | ja | ハブのマシン | Persona サーバー上 |
| `admin-pages-machines.add_link_body` | en | Persona Link on that computer connects to this hub. Good for laptops and computers that change networks. Once it's added you get a pairing link right away; paste it on that computer. | Persona Link on that computer connects to this Persona server. Good for laptops and computers that change networks. Once it's added you get a pairing link right away; paste it on that computer. |
|  | zh-Hans | 由该电脑上的 Persona Link 主动连接到这台 hub，适合笔记本或经常切换网络的电脑。添加后会立即生成配对链接，将其粘贴到该电脑上即可完成配对。 | 由该电脑上的 Persona Link 主动连接到这台 Persona 服务器，适合笔记本或经常切换网络的电脑。添加后会立即生成配对链接，将其粘贴到该电脑上即可完成配对。 |
|  | ja | そのコンピューターのPersona Linkからこのハブに接続します。ノートパソコンやネットワークが変わるコンピューターに向いています。追加するとすぐにペアリングリンクが作成されるので、そのコンピューターで貼り付けてください。 | そのコンピューターのPersona Linkからこの Persona サーバーに接続します。ノートパソコンやネットワークが変わるコンピューターに向いています。追加するとすぐにペアリングリンクが作成されるので、そのコンピューターで貼り付けてください。 |
| `admin-pages-machines.add_service_body` | en | The hub connects to the connector on that computer by address. Good for servers, dev workstations, and other computers with a fixed address the hub can reach. First run this on that computer: | The Persona server connects to the connector on that computer by address. Good for servers, dev workstations, and other computers with a fixed address the Persona server can reach. First run this on that computer: |
|  | zh-Hans | 由 hub 按地址主动连接该电脑上的连接器，适合服务器、开发工作站等地址固定且 hub 可直接访问的电脑。请先在该电脑上运行： | 由 Persona 服务器按地址主动连接该电脑上的连接器，适合服务器、开发工作站等地址固定且 Persona 服务器可直接访问的电脑。请先在该电脑上运行： |
|  | ja | ハブがアドレスを使ってそのコンピューターのコネクタに接続します。サーバーや開発用ワークステーションなど、アドレスが固定でハブから届くコンピューターに向いています。まずそのコンピューターで次を実行します： | Persona サーバーがアドレスを使ってそのコンピューターのコネクタに接続します。サーバーや開発用ワークステーションなど、アドレスが固定で Persona サーバーから届くコンピューターに向いています。まずそのコンピューターで次を実行します： |
| `admin-pages-machines.add_service_title` | en | Add computer · Hub connects | Add computer · Server connects |
|  | zh-Hans | 添加电脑 · hub 主动连接 | 添加电脑 · 服务器主动连接 |
|  | ja | コンピューターを追加 · ハブから接続 | コンピューターを追加 · サーバーから接続 |
| `admin-pages-machines.address_optional_hint` | en | Leave empty to use the one in the link. Fill in if the hub should use another address | Leave empty to use the one in the link. Fill in if the Persona server should use another address |
|  | zh-Hans | 留空则使用链接中的地址；若需要 hub 通过其他地址连接，请在此填写 | 留空则使用链接中的地址；若需要 Persona 服务器通过其他地址连接，请在此填写 |
|  | ja | 空欄ならリンクのアドレスを使います。ハブが別のアドレスで接続する場合に入力してください | 空欄ならリンクのアドレスを使います。Persona サーバーが別のアドレスで接続する場合に入力してください |
| `admin-pages-machines.address_required_hint` | en | The link has no address. Enter a host:port the hub can reach | The link has no address. Enter a host:port the Persona server can reach |
|  | zh-Hans | 链接中未包含地址，请填写 hub 可访问的「主机:端口」 | 链接中未包含地址，请填写 Persona 服务器可访问的「主机:端口」 |
|  | ja | リンクにアドレスがありません。ハブから届くホスト:ポートを入力してください | リンクにアドレスがありません。Persona サーバーから届くホスト:ポートを入力してください |
| `admin-pages-machines.deleted` | en | Deleted. Restart the hub to apply | Deleted. Restart the Persona server to apply |
|  | zh-Hans | 已删除，将在重启 hub 后生效 | 已删除，将在重启 Persona 服务器后生效 |
|  | ja | 削除しました。ハブを再起動すると反映されます | 削除しました。Persona サーバーを再起動すると反映されます |
| `admin-pages-machines.empty_body` | en | Pick a way to add one above: "Computer connects" for laptops, "Hub connects" for servers. | Pick a way to add one above: "Computer connects" for laptops, "Server connects" for servers. |
|  | zh-Hans | 请在上方选择一种方式添加电脑：笔记本建议选择「电脑主动连接」，服务器建议选择「hub 主动连接」。 | 请在上方选择一种方式添加电脑：笔记本建议选择「电脑主动连接」，服务器建议选择「服务器主动连接」。 |
|  | ja | 上の方法から選んで追加してください。ノートパソコンは「コンピューターから接続」、サーバーは「ハブから接続」です。 | 上の方法から選んで追加してください。ノートパソコンは「コンピューターから接続」、サーバーは「サーバーから接続」です。 |
| `admin-pages-machines.link_needs_tls_body` | en | The computer has been added, but the hub has no TLS port yet. Set a TLS listener in Network & access, restart the hub, then create its pairing link from the Computers list. | The computer has been added, but the Persona server has no TLS port yet. Set a TLS listener in Network & access, restart the Persona server, then create its pairing link from the Computers list. |
|  | zh-Hans | 这台电脑已添加，但 hub 尚未开启 TLS 端口。请先在「网络与访问」中配置 TLS 监听并重启 hub，再回到「电脑」列表中为它点击「生成配对链接」。 | 这台电脑已添加，但 Persona 服务器尚未开启 TLS 端口。请先在「网络与访问」中配置 TLS 监听并重启 Persona 服务器，再回到「电脑」列表中为它点击「生成配对链接」。 |
|  | ja | コンピューターは追加されましたが、ハブのTLSポートがまだ開いていません。「ネットワークとアクセス」でTLSの待ち受けを設定してハブを再起動し、「コンピューター」の一覧からペアリングリンクを作成してください。 | コンピューターは追加されましたが、Persona サーバーのTLSポートがまだ開いていません。「ネットワークとアクセス」でTLSの待ち受けを設定して Persona サーバーを再起動し、「コンピューター」の一覧からペアリングリンクを作成してください。 |
| `admin-pages-machines.list_footer` | en | Adding takes effect right away; deleting is written to hub.json and applies after the hub restarts. When a computer has several paths, only one is used at a time: local first, then direct, then via a member hub. If it drops, the next one takes over immediately. | Adding takes effect right away; deleting is written to hub.json and applies after the Persona server restarts. When a computer has several paths, only one is used at a time: local first, then direct, then via a member server. If it drops, the next one takes over immediately. |
|  | zh-Hans | 添加电脑会立即生效；删除操作会写入 hub.json，在重启 hub 后生效。当一台电脑存在多条连接路径时，同一时间仅使用一条（优先本机，其次直连，最后经由成员 hub），当前路径中断时会立即切换到下一条。 | 添加电脑会立即生效；删除操作会写入 hub.json，在重启 Persona 服务器后生效。当一台电脑存在多条连接路径时，同一时间仅使用一条（优先本机，其次直连，最后经由成员服务器），当前路径中断时会立即切换到下一条。 |
|  | ja | 追加はすぐに反映されます。削除はhub.jsonに書き込まれ、ハブの再起動後に反映されます。1台のコンピューターに複数の経路があるときは、同時に使うのは1つだけです。ローカルを優先し、次に直接接続、最後にメンバーハブ経由を使います。切れたらすぐに次の経路に切り替えます。 | 追加はすぐに反映されます。削除はhub.jsonに書き込まれ、Persona サーバーの再起動後に反映されます。1台のコンピューターに複数の経路があるときは、同時に使うのは1つだけです。ローカルを優先し、次に直接接続、最後にメンバーサーバー経由を使います。切れたらすぐに次の経路に切り替えます。 |
| `admin-pages-machines.member_only` | en | Configured only on member "{member}"; the primary hub reaches this computer through it. Delete it from that hub's admin page. | Configured only on member "{member}"; the primary server reaches this computer through it. Delete it from that Persona server's admin page. |
|  | zh-Hans | 此电脑仅配置在成员 hub「{member}」上，中心 hub 会经由它进行连接。如需删除，请前往该成员 hub 的管理界面操作。 | 此电脑仅配置在成员服务器「{member}」上，中心服务器会经由它进行连接。如需删除，请前往该成员服务器的管理界面操作。 |
|  | ja | メンバー「{member}」でのみ設定されており、メインハブはそれを経由してこのコンピューターに接続します。削除はそのハブの管理画面で行ってください。 | メンバー「{member}」でのみ設定されており、メインサーバーはそれを経由してこのコンピューターに接続します。削除はその Persona サーバーの管理画面で行ってください。 |
| `admin-pages-machines.paired_connecting` | en | The hub is connecting to it. It shows as online in the list in a few seconds. | The Persona server is connecting to it. It shows as online in the list in a few seconds. |
|  | zh-Hans | hub 正在建立连接，几秒后它将在列表中显示为在线。 | Persona 服务器正在建立连接，几秒后它将在列表中显示为在线。 |
|  | ja | ハブが接続しています。数秒後に一覧でオンラインと表示されます。 | Persona サーバーが接続しています。数秒後に一覧でオンラインと表示されます。 |
| `admin-pages-machines.pairing` | en | Pairing: the hub is connecting to that computer… | Pairing: the Persona server is connecting to that computer… |
|  | zh-Hans | 正在配对：hub 正在连接该电脑… | 正在配对：Persona 服务器正在连接该电脑… |
|  | ja | ペアリング中：ハブがそのコンピューターに接続しています… | ペアリング中：Persona サーバーがそのコンピューターに接続しています… |
| `admin-pages-machines.pairing_long` | en | Pairing: the hub is connecting to that computer. This can take up to a minute… | Pairing: the Persona server is connecting to that computer. This can take up to a minute… |
|  | zh-Hans | 正在配对：hub 正在连接该电脑，最长可能需要 1 分钟… | 正在配对：Persona 服务器正在连接该电脑，最长可能需要 1 分钟… |
|  | ja | ペアリング中：ハブがそのコンピューターに接続しています。数十秒かかることがあります… | ペアリング中：Persona サーバーがそのコンピューターに接続しています。数十秒かかることがあります… |
| `admin-pages-machines.proxy_hint` | en | Fill in if the hub can only reach it through a SOCKS proxy on some machine | Fill in if the Persona server can only reach it through a SOCKS proxy on some machine |
|  | zh-Hans | 仅在 hub 需要通过某台机器上的 SOCKS 代理才能访问该电脑时填写 | 仅在 Persona 服务器需要通过某台机器上的 SOCKS 代理才能访问该电脑时填写 |
|  | ja | ハブがどこかのマシンのSOCKSプロキシ経由でしか届かない場合に入力してください | Persona サーバーがどこかのマシンのSOCKSプロキシ経由でしか届かない場合に入力してください |
| `admin-pages-machines.repair_body` | en | The connector on this computer no longer recognizes this hub: it was paired with another hub or reinstalled. Run {command} on that computer again (or choose "Let the hub connect" in the menu bar / tray) and paste the new link here. | The connector on this computer no longer recognizes this Persona server: it was paired with another Persona server or reinstalled. Run {command} on that computer again (or choose "Let the hub connect" in the menu bar / tray) and paste the new link here. |
|  | zh-Hans | 该电脑上的连接器已不再认可这台 hub（可能已配对至其他 hub 或经过重装）。请在该电脑上重新运行 {command}（或在菜单栏 / 托盘中选择「让 hub 来连」），并将新生成的链接粘贴到此处。 | 该电脑上的连接器已不再认可这台 Persona 服务器（可能已配对至其他 Persona 服务器或经过重装）。请在该电脑上重新运行 {command}（或在菜单栏 / 托盘中选择「让 hub 来连」），并将新生成的链接粘贴到此处。 |
|  | ja | このコンピューターのコネクタがこのハブを認識しなくなりました。ほかのハブとペアリングされたか、再インストールされています。そのコンピューターで{command}をもう一度実行し（またはメニューバー / トレイで「ハブから接続させる」を選び）、新しく表示されたリンクを貼り付けてください。 | このコンピューターのコネクタがこの Persona サーバーを認識しなくなりました。ほかの Persona サーバーとペアリングされたか、再インストールされています。そのコンピューターで{command}をもう一度実行し（またはメニューバー / トレイで「ハブから接続させる」を選び）、新しく表示されたリンクを貼り付けてください。 |
| `admin-pages-machines.repaired_restart` | en | Re-paired. The address changed, so the hub uses it after a restart | Re-paired. The address changed, so the Persona server uses it after a restart |
|  | zh-Hans | 已重新配对。由于地址已更改，hub 将在重启后使用新地址连接 | 已重新配对。由于地址已更改，Persona 服务器将在重启后使用新地址连接 |
|  | ja | 再ペアリングしました。アドレスが変わったため、ハブの再起動後に新しいアドレスで接続します | 再ペアリングしました。アドレスが変わったため、Persona サーバーの再起動後に新しいアドレスで接続します |
| `admin-pages-machines.subtitle` | en | Computers connected to the hub. One hub is all you need: install the node service on your other computers, then add them here. | Computers connected to the Persona server. One Persona server is all you need: install Persona on your other computers, then add them here. |
|  | zh-Hans | 管理连接到这台 hub 的电脑。通常只需部署这一台 hub，在其他电脑上安装 node 服务后在此添加即可。 | 管理连接到这台 Persona 服务器的电脑。通常只需部署这一台 Persona 服务器，在其他电脑上安装 Persona 后在此添加即可。 |
|  | ja | ハブにつながっているコンピューターです。ハブはこの1台だけで十分です。ほかのコンピューターにnodeサービスを入れてから、ここで追加してください。 | Persona サーバーにつながっているコンピューターです。Persona サーバーはこの1台だけで十分です。ほかのコンピューターに Persona を入れてから、ここで追加してください。 |
| `admin-pages-machines.way_link_desc` | en | Persona Link on that computer connects to the hub, so it works behind NAT and after switching networks. | Persona Link on that computer connects to the Persona server, so it works behind NAT and after switching networks. |
|  | zh-Hans | 由电脑上的 Persona Link 主动连接 hub，处于 NAT 内网或切换网络后仍可正常连接。 | 由电脑上的 Persona Link 主动连接 Persona 服务器，处于 NAT 内网或切换网络后仍可正常连接。 |
|  | ja | そのコンピューターのPersona Linkからハブに接続します。NATの内側でも、ネットワークが変わってもつながります。 | そのコンピューターのPersona Linkから Persona サーバーに接続します。NATの内側でも、ネットワークが変わってもつながります。 |
| `admin-pages-machines.way_service` | en | Hub connects | Server connects |
|  | zh-Hans | hub 主动连接 | 服务器主动连接 |
|  | ja | ハブから接続 | サーバーから接続 |
| `admin-pages-machines.way_service_desc` | en | The hub connects to the connector on that computer by address, optionally through a SOCKS proxy. | The Persona server connects to the connector on that computer by address, optionally through a SOCKS proxy. |
|  | zh-Hans | 由 hub 按地址主动连接该电脑上的连接器，也支持通过 SOCKS 代理连接。 | 由 Persona 服务器按地址主动连接该电脑上的连接器，也支持通过 SOCKS 代理连接。 |
|  | ja | ハブがアドレスを使ってそのコンピューターのコネクタに接続します。SOCKSプロキシ経由でも接続できます。 | Persona サーバーがアドレスを使ってそのコンピューターのコネクタに接続します。SOCKSプロキシ経由でも接続できます。 |
| `admin-pages-network.access_env_body` | en | This hub's environment sets the access range, so it can't be changed here. Edit the value in .env (or systemd's Environment), then restart the hub. | This Persona server's environment sets the access range, so it can't be changed here. Edit the value in .env (or systemd's Environment), then restart the Persona server. |
|  | zh-Hans | 这台 hub 的访问范围由环境变量指定，无法在此修改。请编辑 .env 文件（或 systemd 的 Environment 配置），然后重启 hub。 | 这台 Persona 服务器的访问范围由环境变量指定，无法在此修改。请编辑 .env 文件（或 systemd 的 Environment 配置），然后重启 Persona 服务器。 |
|  | ja | このハブの環境変数でアクセス範囲が指定されているため、ここでは変更できません。.env（またはsystemdのEnvironment）の値を変更してから、ハブを再起動してください。 | この Persona サーバーの環境変数でアクセス範囲が指定されているため、ここでは変更できません。.env（またはsystemdのEnvironment）の値を変更してから、Persona サーバーを再起動してください。 |
| `admin-pages-network.access_footer` | en | Outside the range, /admin looks like any missing page, so nobody can tell there's an admin page. You can only narrow the range here. To widen it, run {command} on the hub machine or use the deploy script. | Outside the range, /admin looks like any missing page, so nobody can tell there's an admin page. You can only narrow the range here. To widen it, run {command} on the computer running the Persona server or use the deploy script. |
|  | zh-Hans | 允许范围之外的来源访问 /admin 时会看到普通的页面不存在提示，无法得知管理界面的存在。此处仅支持缩小访问范围；如需放宽，请在 hub 机器上运行 {command} 或使用部署脚本。 | 允许范围之外的来源访问 /admin 时会看到普通的页面不存在提示，无法得知管理界面的存在。此处仅支持缩小访问范围；如需放宽，请在运行 Persona 服务器的电脑上执行 {command} 或使用部署脚本。 |
|  | ja | 範囲外から/adminを開くと存在しないページと同じに見え、管理画面があることはわかりません。ここでは範囲を狭めることだけができます。広げるにはハブのマシンで{command}を実行するか、デプロイスクリプトを使ってください。 | 範囲外から/adminを開くと存在しないページと同じに見え、管理画面があることはわかりません。ここでは範囲を狭めることだけができます。広げるには Persona サーバーを動かしているコンピューターで{command}を実行するか、デプロイスクリプトを使ってください。 |
| `admin-pages-network.access_wider` | en | Wider than the current range. Only the hub machine can widen it | Wider than the current range. Only the computer running the Persona server can widen it |
|  | zh-Hans | 超出当前访问范围，仅支持在 hub 机器上放宽 | 超出当前访问范围，仅支持在运行 Persona 服务器的电脑上放宽 |
|  | ja | 現在より広い範囲です。広げられるのはハブのマシン上だけです | 現在より広い範囲です。広げられるのは Persona サーバーを動かしているコンピューター上だけです |
| `admin-pages-network.endpoints_footer` | en | Auto-discovered IPv6 / LAN addresses plus the ones configured above. They're rediscovered with the new config after a restart. | Auto-discovered IPv6 / LAN addresses plus the ones configured above. They're rediscovered with the new config after the Persona server restarts. |
|  | zh-Hans | 包含自动发现的 IPv6 / 局域网地址以及上方手动配置的地址。重启 hub 后会按新配置重新发现。 | 包含自动发现的 IPv6 / 局域网地址以及上方手动配置的地址。重启 Persona 服务器后会按新配置重新发现。 |
|  | ja | 自動検出したIPv6 / LANのアドレスと、上で設定したアドレスです。再起動後に新しい設定で検出し直します。 | 自動検出したIPv6 / LANのアドレスと、上で設定したアドレスです。Persona サーバーの再起動後に新しい設定で検出し直します。 |
| `admin-pages-network.lockout_body` | en | Your address {address} isn't in "{scope}". After the change you won't be able to open this page; to widen it again, run {command} on the hub machine. | Your address {address} isn't in "{scope}". After the change you won't be able to open this page; to widen it again, run {command} on the computer running the Persona server. |
|  | zh-Hans | 你当前的地址 {address} 不在「{scope}」范围内。修改后你将无法再打开此管理界面；如需重新放宽范围，只能在 hub 机器上运行 {command}。 | 你当前的地址 {address} 不在「{scope}」范围内。修改后你将无法再打开此管理界面；如需重新放宽范围，只能在运行 Persona 服务器的电脑上执行 {command}。 |
|  | ja | 現在のアドレス{address}は「{scope}」に含まれていません。変更するとこのページを開けなくなります。範囲を広げ直すには、ハブのマシンで{command}を実行するしかありません。 | 現在のアドレス{address}は「{scope}」に含まれていません。変更するとこのページを開けなくなります。範囲を広げ直すには、Persona サーバーを動かしているコンピューターで{command}を実行するしかありません。 |
| `admin-pages-network.password_footer` | en | Changing the password signs out every other browser. If you forget it, run personad hub admin reset-password on the hub machine. | Changing the password signs out every other browser. If you forget it, run personad hub admin reset-password on the computer running the Persona server. |
|  | zh-Hans | 修改密码后，其他浏览器的登录状态将全部失效。如忘记密码，请在 hub 机器上运行 personad hub admin reset-password 重置。 | 修改密码后，其他浏览器的登录状态将全部失效。如忘记密码，请在运行 Persona 服务器的电脑上执行 personad hub admin reset-password 重置。 |
|  | ja | パスワードを変更すると、ほかのブラウザーのログインはすべて無効になります。忘れた場合は、ハブのマシンでpersonad hub admin reset-passwordを実行してください。 | パスワードを変更すると、ほかのブラウザーのログインはすべて無効になります。忘れた場合は、Persona サーバーを動かしているコンピューターでpersonad hub admin reset-passwordを実行してください。 |
| `admin-pages-network.public_footer` | en | Saved to hub.json; takes effect after the hub restarts. Entering an address doesn't open ports, change the firewall, or update DNS. | Saved to hub.json; takes effect after the Persona server restarts. Entering an address doesn't open ports, change the firewall, or update DNS. |
|  | zh-Hans | 更改会写入 hub.json，并在重启 hub 后生效。仅填写地址不会自动开放端口、放行防火墙或更新 DNS。 | 更改会写入 hub.json，并在重启 Persona 服务器后生效。仅填写地址不会自动开放端口、放行防火墙或更新 DNS。 |
|  | ja | 保存するとhub.jsonに書き込まれ、ハブの再起動後に反映されます。アドレスを入力しても、ポートの開放、ファイアウォールの許可、DNSの更新は行われません。 | 保存するとhub.jsonに書き込まれ、Persona サーバーの再起動後に反映されます。アドレスを入力しても、ポートの開放、ファイアウォールの許可、DNSの更新は行われません。 |
| `admin-pages-network.public_saved` | en | Saved. Restart the hub to apply | Saved. Restart the Persona server to apply |
|  | zh-Hans | 已保存，将在重启 hub 后生效 | 已保存，将在重启 Persona 服务器后生效 |
|  | ja | 保存しました。ハブを再起動すると反映されます | 保存しました。Persona サーバーを再起動すると反映されます |
| `admin-pages-network.security_footer` | en | These affect what the app trusts. Change them only in the security section of hub.json on the hub machine. | These affect what the app trusts. Change them only in the security section of hub.json on the computer running the Persona server. |
|  | zh-Hans | 这些选项会影响 App 的信任判断，仅可在 hub 机器上修改 hub.json 中的 security 配置。 | 这些选项会影响 App 的信任判断，仅可在运行 Persona 服务器的电脑上修改 hub.json 中的 security 配置。 |
|  | ja | アプリの信頼判定に影響します。変更はハブのマシンでhub.jsonのsecurityを編集してください。 | アプリの信頼判定に影響します。変更は Persona サーバーを動かしているコンピューターでhub.jsonのsecurityを編集してください。 |
| `admin-pages-network.subtitle` | en | How the hub is reached, and who can open this admin page. | How the Persona server is reached, and who can open this admin page. |
|  | zh-Hans | 配置 hub 的访问方式以及管理界面的访问权限。 | 配置 Persona 服务器的访问方式以及管理界面的访问权限。 |
|  | ja | ハブへのアクセス方法と、この管理画面を開ける相手を設定します。 | Persona サーバーへのアクセス方法と、この管理画面を開ける相手を設定します。 |
| `admin-pages-network.tls_listen_hint` | en | e.g. :18662. Once on, internet access and linked hubs use only this port. Turning it on the first time creates a self-signed certificate | e.g. :18662. Once on, internet access and linked servers use only this port. Turning it on the first time creates a self-signed certificate |
|  | zh-Hans | 例如 :18662。开启后，公网访问和 hub 互联将仅使用此端口；首次开启会自动生成自签名证书 | 例如 :18662。开启后，公网访问和互联功能将仅使用此端口；首次开启会自动生成自签名证书 |
|  | ja | 例：:18662。オンにすると、インターネットとハブ連携はこのポートだけを使います。初回は自己署名証明書を作成します | 例：:18662。オンにすると、インターネットとサーバー連携はこのポートだけを使います。初回は自己署名証明書を作成します |
| `admin-pages-network.tls_listen_on` | en | Listening on {listen}, fingerprint {fp}…. Leave empty to turn TLS off (Persona Link and linked hubs need it) | Listening on {listen}, fingerprint {fp}…. Leave empty to turn TLS off (Persona Link and linked servers need it) |
|  | zh-Hans | 当前监听 {listen}，公钥指纹 {fp}…。留空即可关闭 TLS（Persona Link 和 hub 互联依赖 TLS） | 当前监听 {listen}，公钥指纹 {fp}…。留空即可关闭 TLS（Persona Link 和互联功能依赖 TLS） |
|  | ja | {listen}で待ち受け中、フィンガープリント{fp}…。空にするとTLSをオフにします（Persona Linkとハブ連携には必要です） | {listen}で待ち受け中、フィンガープリント{fp}…。空にするとTLSをオフにします（Persona Linkとサーバー連携には必要です） |
| `admin-pages-overview.add_first_body` | en | The Persona server isn't connected to any other computer yet. One Persona server is all you need: install Persona on your other computers, then add them here. Pick "Computer connects" for laptops and "Hub connects" for servers and dev workstations. | The Persona server isn't connected to any other computer yet. One Persona server is all you need: install Persona on your other computers, then add them here. Pick "Computer connects" for laptops and "Server connects" for servers and dev workstations. |
|  | zh-Hans | Persona 服务器尚未连接其他电脑。通常只需部署这一台 Persona 服务器，在其他电脑上安装 Persona 后在此添加即可：笔记本建议选择「电脑主动连接」，服务器和开发工作站建议选择「hub 主动连接」。 | Persona 服务器尚未连接其他电脑。通常只需部署这一台 Persona 服务器，在其他电脑上安装 Persona 后在此添加即可：笔记本建议选择「电脑主动连接」，服务器和开发工作站建议选择「服务器主动连接」。 |
|  | ja | この Persona サーバーにはまだほかのコンピューターがつながっていません。Persona サーバーはこの1台だけで十分です。ほかのコンピューターに Persona を入れてから、ここで追加してください。ノートパソコンは「コンピューターから接続」、サーバーや開発用ワークステーションは「ハブから接続」を選びます。 | この Persona サーバーにはまだほかのコンピューターがつながっていません。Persona サーバーはこの1台だけで十分です。ほかのコンピューターに Persona を入れてから、ここで追加してください。ノートパソコンは「コンピューターから接続」、サーバーや開発用ワークステーションは「サーバーから接続」を選びます。 |
| `admin-pages-overview.doctor_footer` | en | Same as running personad hub doctor on the hub machine: config, TLS certificate, candidate addresses, IPv6, firewall. Read-only. | Same as running personad hub doctor on the computer running the Persona server: config, TLS certificate, candidate addresses, IPv6, firewall. Read-only. |
|  | zh-Hans | 与在 hub 机器上运行 personad hub doctor 的检查项相同，涵盖配置、TLS 证书、候选地址、IPv6 和防火墙，且均为只读操作。 | 与在运行 Persona 服务器的电脑上执行 personad hub doctor 的检查项相同，涵盖配置、TLS 证书、候选地址、IPv6 和防火墙，且均为只读操作。 |
|  | ja | ハブのマシンでpersonad hub doctorを実行するのと同じです。設定、TLS証明書、候補アドレス、IPv6、ファイアウォールを確認します。読み取りのみです。 | Persona サーバーを動かしているコンピューターでpersonad hub doctorを実行するのと同じです。設定、TLS証明書、候補アドレス、IPv6、ファイアウォールを確認します。読み取りのみです。 |
| `admin-pages-overview.doctor_ran` | en | Checked {time}. Read-only, no config changes; doesn't test whether the internet can reach the hub. | Checked {time}. Read-only, no config changes; doesn't test whether the internet can reach the Persona server. |
| `admin-pages-overview.endpoints_footer` | en | Addresses the hub found locally or was configured with. After sign-in the app gets them and uses one it can reach. Being listed doesn't mean they're reachable from the internet. | Addresses the Persona server found locally or was configured with. After sign-in the app gets them and uses one it can reach. Being listed doesn't mean they're reachable from the internet. |
|  | zh-Hans | 包含 hub 在本机自动发现的地址以及手动配置的地址。App 登录后会获取这些地址并自动选择可用的一条，但列在此处并不代表可从公网访问。 | 包含 Persona 服务器在本机自动发现的地址以及手动配置的地址。App 登录后会获取这些地址并自动选择可用的一条，但列在此处并不代表可从公网访问。 |
|  | ja | ハブがローカルで見つけた、または設定されたアドレスです。アプリはサインイン後にこれを受け取り、つながるものを使います。インターネットから届くとは限りません。 | Persona サーバーがローカルで見つけた、または設定されたアドレスです。アプリはサインイン後にこれを受け取り、つながるものを使います。インターネットから届くとは限りません。 |
| `admin-pages-overview.fingerprint_hint` | en | Apps use this to recognize this hub. If the key changes, devices have to pair again | Apps use this to recognize this Persona server. If the key changes, devices have to pair again |
|  | zh-Hans | App 通过此指纹识别这台 hub。若更换密钥，已配对设备需重新配对 | App 通过此指纹识别这台 Persona 服务器。若更换密钥，已配对设备需重新配对 |
|  | ja | アプリはこれでこのハブを見分けます。鍵を変えたらデバイスの再ペアリングが必要です | アプリはこれでこの Persona サーバーを見分けます。鍵を変えたらデバイスの再ペアリングが必要です |
| `admin-pages-overview.hub_id` | en | Hub ID | Server ID |
|  | zh-Hans | hub ID | 服务器 ID |
|  | ja | ハブID | サーバー ID |
| `admin-pages-overview.hub_id_hint` | en | Use it to confirm it's this hub when linking or pairing | Use it to confirm it's this Persona server when linking or pairing |
|  | zh-Hans | 用于在互联或配对时核对这台 hub 的身份 | 用于在互联或配对时核对这台 Persona 服务器的身份 |
|  | ja | ハブ連携やペアリングのとき、このハブかどうかを確認するのに使います | サーバー連携やペアリングのとき、この Persona サーバーかどうかを確認するのに使います |
| `admin-pages-overview.name_hint` | en | The name the app and other hubs see | The name the app and other Persona servers see |
|  | zh-Hans | 显示在 App 和其他 hub 中的名称 | 显示在 App 和其他 Persona 服务器中的名称 |
|  | ja | アプリやほかのハブに表示される名前 | アプリやほかの Persona サーバーに表示される名前 |
| `admin-pages-overview.name_label` | en | Hub name | Server name |
|  | zh-Hans | hub 名称 | 服务器名称 |
|  | ja | ハブの名前 | サーバー名 |
| `admin-pages-overview.section_server` | en |  | Persona server |
|  | zh-Hans |  | Persona 服务器 |
|  | ja |  | Persona サーバー |
| `admin-pages-overview.subtitle` | en | This hub's status. Changes are written back to hub.json on the hub machine. | This Persona server's status. Changes are written back to hub.json on the computer running the Persona server. |
|  | zh-Hans | 查看这台 hub 的运行状态。相关更改会写回 hub 机器上的 hub.json。 | 查看这台 Persona 服务器的运行状态。相关更改会写回运行 Persona 服务器的电脑上的 hub.json。 |
|  | ja | このハブの状態です。変更はハブのマシンのhub.jsonに書き戻されます。 | この Persona サーバーの状態です。変更は Persona サーバーを動かしているコンピューターのhub.jsonに書き戻されます。 |
| `admin-pages-overview.tls_listen_hint` | en | HTTPS / WSS. Internet access and linked hubs use only this port | HTTPS / WSS. Internet access and linked servers use only this port |
|  | zh-Hans | HTTPS / WSS。公网访问和 hub 互联仅使用此端口 | HTTPS / WSS。公网访问和互联功能仅使用此端口 |
|  | ja | HTTPS / WSS。インターネットとハブ連携はこのポートだけを使います | HTTPS / WSS。インターネットとサーバー連携はこのポートだけを使います |
| `admin-pages-overview.tls_off_hint` | en | Without TLS there's no safe internet access and no linking with other hubs | Without TLS there's no safe internet access and no linking with other Persona servers |
|  | zh-Hans | 未开启 TLS 时，无法通过公网安全访问，也无法与其他 hub 互联 | 未开启 TLS 时，无法通过公网安全访问，也无法与其他 Persona 服务器互联 |
|  | ja | TLSがオフだと、インターネットから安全にアクセスできず、ほかのハブとも連携できません | TLSがオフだと、インターネットから安全にアクセスできず、ほかの Persona サーバーとも連携できません |
| `admin-pages-peers.add_hub` | en | Add hub | Add server |
|  | zh-Hans | 添加 hub | 添加服务器 |
|  | ja | ハブを追加 | サーバーを追加 |
| `admin-pages-peers.address_placeholder` | en | https://192.0.2.20:18662 or hub.example.com:18662 | https://192.0.2.20:18662 or persona.example.com:18662 |
|  | zh-Hans | https://192.0.2.20:18662 或 hub.example.com:18662 | https://192.0.2.20:18662 或 persona.example.com:18662 |
|  | ja | https://192.0.2.20:18662 または hub.example.com:18662 | https://192.0.2.20:18662 または persona.example.com:18662 |
| `admin-pages-peers.code_field_check_first` | en | Verify the other hub's address first | Verify the other Persona server's address first |
|  | zh-Hans | 请先核对对方 hub 的地址 | 请先核对对方 Persona 服务器的地址 |
|  | ja | 先に相手のアドレスを確認してください | 先に相手の Persona サーバーのアドレスを確認してください |
| `admin-pages-peers.code_field_hint` | en | From the other hub's admin page under Linked hubs › Create link code. Valid for 10 minutes, works once | From the other server's admin page under Linked servers › Create link code. Valid for 10 minutes, works once |
|  | ja | 相手の管理画面の「ハブ連携 › 連携コードを作成」で作成します。有効期間は10分で、使えるのは1回だけです | 相手の管理画面の「サーバー連携 › 連携コードを作成」で作成します。有効期間は10分で、使えるのは1回だけです |
| `admin-pages-peers.code_field_no_tls` | en | The other hub needs TLS on before it can link | The other server needs TLS on before it can link |
|  | zh-Hans | 需先在对方 hub 开启 TLS 才能建立互联 | 需先在对方服务器开启 TLS 才能建立互联 |
| `admin-pages-peers.code_hint_expired` | en | Paste it on the other hub's admin page under Linked hubs › Add hub, after verifying this hub. It works once. {expired} | Paste it on the other server's admin page under Linked servers › Add server, after verifying this server. It works once. {expired} |
|  | zh-Hans | 请在另一台 hub 的管理界面进入「互联 › 添加 hub」，核对这台 hub 的身份后粘贴。该互联码仅可使用一次。{expired} | 请在另一台服务器的管理界面进入「互联 › 添加服务器」，核对这台服务器的身份后粘贴。该互联码仅可使用一次。{expired} |
|  | ja | もう一方のハブの管理画面「ハブ連携 › ハブを追加」でこのハブを確認してから貼り付けてください。使えるのは1回だけです。{expired} | もう一方のサーバーの管理画面「サーバー連携 › サーバーを追加」でこのサーバーを確認してから貼り付けてください。使えるのは1回だけです。{expired} |
| `admin-pages-peers.code_hint_left` | en | Paste it on the other hub's admin page under Linked hubs › Add hub, after verifying this hub. It works once and expires in {left}. | Paste it on the other server's admin page under Linked servers › Add server, after verifying this server. It works once and expires in {left}. |
|  | zh-Hans | 请在另一台 hub 的管理界面进入「互联 › 添加 hub」，核对这台 hub 的身份后粘贴。该互联码仅可使用一次，将于 {left} 后过期。 | 请在另一台服务器的管理界面进入「互联 › 添加服务器」，核对这台服务器的身份后粘贴。该互联码仅可使用一次，将于 {left} 后过期。 |
|  | ja | もう一方のハブの管理画面「ハブ連携 › ハブを追加」でこのハブを確認してから貼り付けてください。使えるのは1回だけで、あと{left}で期限切れになります。 | もう一方のサーバーの管理画面「サーバー連携 › サーバーを追加」でこのサーバーを確認してから貼り付けてください。使えるのは1回だけで、あと{left}で期限切れになります。 |
| `admin-pages-peers.code_title` | en | This hub's link code | This server's link code |
|  | zh-Hans | 这台 hub 的互联码 | 这台服务器的互联码 |
|  | ja | このハブの連携コード | このサーバーの連携コード |
| `admin-pages-peers.code_warning` | en | A hub with this code can see all of this hub's computers. Only give it to your own hubs. | A Persona server with this code can see all of this server's computers. Only give it to your own servers. |
|  | zh-Hans | 获得此互联码的 hub 可以访问这台 hub 下的所有电脑，请仅将其用于你自己的 hub。 | 获得此互联码的 Persona 服务器可以访问这台服务器下的所有电脑，请仅将其用于你自己的服务器。 |
|  | ja | このコードを持つハブは、このハブのすべてのコンピューターを見られます。自分のハブにだけ渡してください。 | このコードを持つ Persona サーバーは、このサーバーのすべてのコンピューターを見られます。自分のサーバーにだけ渡してください。 |
| `admin-pages-peers.discovered` | en | Discovered hubs | Discovered servers |
|  | zh-Hans | 发现的 hub | 发现的服务器 |
|  | ja | 見つかったハブ | 見つかったサーバー |
| `admin-pages-peers.discovered_empty` | en | No other hubs found on your LAN. | No other Persona servers found on your LAN. |
|  | zh-Hans | 未在局域网中发现其他 hub。 | 未在局域网中发现其他 Persona 服务器。 |
|  | ja | LANでほかのハブは見つかりませんでした。 | LANでほかの Persona サーバーは見つかりませんでした。 |
| `admin-pages-peers.discovered_footer` | en | Hubs announcing themselves over mDNS on your LAN. Docker bridge networks don't receive these announcements; use Add hub and enter the address instead. | Persona servers announcing themselves over mDNS on your LAN. Docker bridge networks don't receive these announcements; use Add server and enter the address instead. |
|  | zh-Hans | 显示在局域网中通过 mDNS 广播的 hub。Docker 桥接网络无法接收此类广播，请改用「添加 hub」手动填写地址。 | 显示在局域网中通过 mDNS 广播的 Persona 服务器。Docker 桥接网络无法接收此类广播，请改用「添加服务器」手动填写地址。 |
|  | ja | LANでmDNSにより自身を通知しているハブです。Dockerのブリッジネットワークでは通知を受け取れないため、「ハブを追加」でアドレスを入力してください。 | LANでmDNSにより自身を通知している Persona サーバーです。Dockerのブリッジネットワークでは通知を受け取れないため、「サーバーを追加」でアドレスを入力してください。 |
| `admin-pages-peers.group_footer` | en | The primary hub serves every app, keeps all state, and connects to every computer; member hubs hand their requests and computers to it. If the primary can't be reached it isn't replaced automatically; set a new one here when needed. Term {term}. | The primary server serves every app, keeps all state, and connects to every computer; member servers hand their requests and computers to it. If the primary can't be reached it isn't replaced automatically; set a new one here when needed. Term {term}. |
|  | zh-Hans | 中心 hub 负责服务所有 App、保存全部状态并连接所有电脑；成员 hub 会将请求及自身连接的电脑转发给中心 hub。当中心 hub 无法连接时，系统不会自动切换，如有需要可在此手动指定新的中心 hub。任期号：{term}。 | 中心服务器负责服务所有 App、保存全部状态并连接所有电脑；成员服务器会将请求及自身连接的电脑转发给中心服务器。当中心服务器无法连接时，系统不会自动切换，如有需要可在此手动指定新的中心服务器。任期号：{term}。 |
|  | ja | メインハブはすべてのアプリに応答し、すべての状態を保存し、すべてのコンピューターに接続します。メンバーハブはリクエストと自分のコンピューターをメインハブに任せます。メインハブに接続できなくても自動では切り替わらないので、必要ならここで手動で設定してください。任期{term}。 | メインサーバーはすべてのアプリに応答し、すべての状態を保存し、すべてのコンピューターに接続します。メンバーサーバーはリクエストと自分のコンピューターをメインサーバーに任せます。メインサーバーに接続できなくても自動では切り替わらないので、必要ならここで手動で設定してください。任期{term}。 |
| `admin-pages-peers.group_title` | zh-Hans | 组内 hub · {count} 台 | 组内服务器 · {count} 台 |
|  | ja | グループのハブ · {count}台 | グループのサーバー · {count}台 |
| `admin-pages-peers.group_title_one` | en | Hubs in the group · {count} | Servers in the group · {count} |
| `admin-pages-peers.group_title_other` | en | Hubs in the group · {count} | Servers in the group · {count} |
| `admin-pages-peers.linked_empty` | en | Not linked with any hub yet | Not linked with any server yet |
|  | zh-Hans | 暂未与其他 hub 互联 | 暂未与其他服务器互联 |
|  | ja | まだほかのハブと連携していません | まだほかのサーバーと連携していません |
| `admin-pages-peers.linked_empty_body` | en | On the other hub's admin page, choose Create link code. Then choose Add hub here: verify the other hub first, then paste the code. | On the other server's admin page, choose Create link code. Then choose Add server here: verify the other server first, then paste the code. |
|  | zh-Hans | 请先在另一台 hub 的管理界面点击「生成互联码」，再回到此处点击「添加 hub」：核对对方身份后粘贴互联码即可。 | 请先在另一台服务器的管理界面点击「生成互联码」，再回到此处点击「添加服务器」：核对对方身份后粘贴互联码即可。 |
|  | ja | もう一方のハブの管理画面で「連携コードを作成」し、ここで「ハブを追加」します。先に相手を確認してから、コードを貼り付けてください。 | もう一方のサーバーの管理画面で「連携コードを作成」し、ここで「サーバーを追加」します。先に相手を確認してから、コードを貼り付けてください。 |
| `admin-pages-peers.missing_body` | en | After you update the hub, you can see hubs found on your LAN, create and enter link codes, and check link status here. | After you update the Persona server, you can see Persona servers found on your LAN, create and enter link codes, and check link status here. |
|  | zh-Hans | 升级 hub 后，你可以在此处查看局域网中发现的 hub、生成与输入互联码，以及查看连接状态。 | 升级 Persona 服务器后，你可以在此处查看局域网中发现的 Persona 服务器、生成与输入互联码，以及查看连接状态。 |
|  | ja | ハブを更新すると、LANで見つかったハブの確認、連携コードの作成と入力、リンクの状態確認がここでできるようになります。 | Persona サーバーを更新すると、LANで見つかった Persona サーバーの確認、連携コードの作成と入力、リンクの状態確認がここでできるようになります。 |
| `admin-pages-peers.missing_title` | en | This hub version doesn't support linking | This version of the Persona server doesn't support linking |
|  | zh-Hans | 当前版本的 hub 暂不支持互联 | 当前版本的 Persona 服务器暂不支持互联 |
|  | ja | このバージョンのハブはハブ連携に対応していません | このバージョンの Persona サーバーはサーバー連携に対応していません |
| `admin-pages-peers.now_center_named` | zh-Hans | 已将「{name}」设为中心 hub | 已将「{name}」设为中心服务器 |
| `admin-pages-peers.now_center_self` | en | This hub is now the primary | This server is now the primary |
|  | zh-Hans | 已将这台 hub 设为中心 hub | 已将这台服务器设为中心服务器 |
|  | ja | このハブがメインになりました | このサーバーがメインになりました |
| `admin-pages-peers.old_center_offline` | zh-Hans | 当前无法连接到原中心 hub「{old}」。确认切换后，待其恢复在线时将自动转为成员 hub。 | 当前无法连接到原中心服务器「{old}」。确认切换后，待其恢复在线时将自动转为成员服务器。 |
|  | ja | 現在のメインハブ「{old}」に接続できません。メインを変更すると、戻ってきたときにメンバーになります。 | 現在のメインサーバー「{old}」に接続できません。メインを変更すると、戻ってきたときにメンバーになります。 |
| `admin-pages-peers.probe_hub_id` | en | Hub ID | Server ID |
|  | zh-Hans | hub ID | 服务器 ID |
|  | ja | ハブID | サーバー ID |
| `admin-pages-peers.probe_no_tls` | en | The other hub has TLS off, so it can't link. Turn on TLS in its admin page under Network & access, restart that hub, then verify again. | The other server has TLS off, so it can't link. Turn on TLS in its admin page under Network & access, restart that server, then verify again. |
|  | zh-Hans | 对方尚未开启 TLS，无法建立互联。请先在对方的管理界面进入「网络与访问」开启 TLS，重启该 hub 后再重新核对。 | 对方尚未开启 TLS，无法建立互联。请先在对方的管理界面进入「网络与访问」开启 TLS，重启该服务器后再重新核对。 |
|  | ja | 相手のハブはTLSがオフのため連携できません。相手の管理画面の「ネットワークとアクセス」でTLSをオンにし、そのハブを再起動してから、もう一度確認してください。 | 相手のサーバーはTLSがオフのため連携できません。相手の管理画面の「ネットワークとアクセス」でTLSをオンにし、そのサーバーを再起動してから、もう一度確認してください。 |
| `admin-pages-peers.probe_ok` | en | Check that the hub ID and public key fingerprint match what the other hub's Overview shows before you continue. If they don't match, don't link: you may have the wrong address, or someone in between is impersonating it. | Check that the server ID and public key fingerprint match what the other server's Overview shows before you continue. If they don't match, don't link: you may have the wrong address, or someone in between is impersonating it. |
|  | zh-Hans | 请先确认此处的 hub ID 和公钥指纹与对方管理界面「概览」中显示的一致，再继续操作。若不一致，请勿建立互联——你可能填错了地址，或存在中间人冒充风险。 | 请先确认此处的服务器 ID 和公钥指纹与对方管理界面「概览」中显示的一致，再继续操作。若不一致，请勿建立互联——你可能填错了地址，或存在中间人冒充风险。 |
|  | ja | 相手の管理画面の「概要」に表示されたハブIDと公開鍵のフィンガープリントが一致することを確認してから続けてください。一致しない場合は連携しないでください。接続先の間違いか、途中でなりすましが行われている可能性があります。 | 相手の管理画面の「概要」に表示されたサーバー ID と公開鍵のフィンガープリントが一致することを確認してから続けてください。一致しない場合は連携しないでください。接続先の間違いか、途中でなりすましが行われている可能性があります。 |
| `admin-pages-peers.rarely_needed_body` | en | You only need linked hubs when two places each have an always-on hub that can't reach the other, or when you already run several hubs and want to merge them. We recommend a single hub: install the node service on your other computers and add them under Computers. | You only need linked servers when two places each have an always-on Persona server that can't reach the other, or when you already run several and want to merge them. We recommend a single Persona server: install Persona on your other computers and add them under Computers. |
|  | zh-Hans | 仅当你需要在两个互不相通的网络环境分别部署常驻 hub，或想合并已运行的多台 hub 时，才需要使用互联功能。一般建议只部署一台 hub，在其他电脑上安装 node 服务并在「电脑」页面中添加。 | 仅当你需要在两个互不相通的网络环境分别部署常驻的 Persona 服务器，或想合并已运行的多台服务器时，才需要使用互联功能。一般建议只部署一台 Persona 服务器，在其他电脑上安装 Persona 并在「电脑」页面中添加。 |
|  | ja | ハブ連携が必要なのは、常時稼働のハブが2か所にあって互いに接続できない場合や、すでに複数のハブがあってまとめたい場合だけです。ハブは1台にして、ほかのコンピューターにはnodeサービスを入れ、「コンピューター」で追加することをおすすめします。 | サーバー連携が必要なのは、常時稼働の Persona サーバーが2か所にあって互いに接続できない場合や、すでに複数のサーバーがあってまとめたい場合だけです。Persona サーバーは1台にして、ほかのコンピューターには Persona を入れ、「コンピューター」で追加することをおすすめします。 |
| `admin-pages-peers.set_center_body_demote_named` | en | Afterwards "{name}" manages the group's device credentials, push, sessions, and every computer. The app is routed to it whichever hub in the group it connects to. The current primary, "{old}", becomes a member. | Afterwards "{name}" manages the group's device credentials, push, sessions, and every computer. The app is routed to it whichever Persona server in the group it connects to. The current primary, "{old}", becomes a member. |
|  | zh-Hans | 设置后，组内的设备凭据、推送、会话以及所有电脑将改由「{name}」统一管理，App 无论连接组内哪台 hub 都会自动路由至它。原中心 hub「{old}」将变为成员 hub。 | 设置后，组内的设备凭据、推送、会话以及所有电脑将改由「{name}」统一管理，App 无论连接组内哪台 Persona 服务器都会自动路由至它。原中心服务器「{old}」将变为成员服务器。 |
|  | ja | 設定後は、グループのデバイス認証情報、プッシュ、セッション、すべてのコンピューターを「{name}」が管理します。アプリがグループのどのハブに接続しても、このハブに転送されます。現在のメインハブ「{old}」はメンバーになります。 | 設定後は、グループのデバイス認証情報、プッシュ、セッション、すべてのコンピューターを「{name}」が管理します。アプリがグループのどの Persona サーバーに接続しても、このサーバーに転送されます。現在のメインサーバー「{old}」はメンバーになります。 |
| `admin-pages-peers.set_center_body_demote_self` | en | Afterwards this hub manages the group's device credentials, push, sessions, and every computer. The app is routed to it whichever hub in the group it connects to. The current primary, "{old}", becomes a member. | Afterwards this Persona server manages the group's device credentials, push, sessions, and every computer. The app is routed to it whichever server in the group it connects to. The current primary, "{old}", becomes a member. |
|  | zh-Hans | 设置后，组内的设备凭据、推送、会话以及所有电脑将改由这台 hub 统一管理，App 无论连接组内哪台 hub 都会自动路由至它。原中心 hub「{old}」将变为成员 hub。 | 设置后，组内的设备凭据、推送、会话以及所有电脑将改由这台 Persona 服务器统一管理，App 无论连接组内哪台服务器都会自动路由至它。原中心服务器「{old}」将变为成员服务器。 |
|  | ja | 設定後は、グループのデバイス認証情報、プッシュ、セッション、すべてのコンピューターをこのハブが管理します。アプリがグループのどのハブに接続しても、このハブに転送されます。現在のメインハブ「{old}」はメンバーになります。 | 設定後は、グループのデバイス認証情報、プッシュ、セッション、すべてのコンピューターをこの Persona サーバーが管理します。アプリがグループのどのサーバーに接続しても、このサーバーに転送されます。現在のメインサーバー「{old}」はメンバーになります。 |
| `admin-pages-peers.set_center_body_named` | en | Afterwards "{name}" manages the group's device credentials, push, sessions, and every computer. The app is routed to it whichever hub in the group it connects to. | Afterwards "{name}" manages the group's device credentials, push, sessions, and every computer. The app is routed to it whichever Persona server in the group it connects to. |
|  | zh-Hans | 设置后，组内的设备凭据、推送、会话以及所有电脑将改由「{name}」统一管理，App 无论连接组内哪台 hub 都会自动路由至它。 | 设置后，组内的设备凭据、推送、会话以及所有电脑将改由「{name}」统一管理，App 无论连接组内哪台 Persona 服务器都会自动路由至它。 |
|  | ja | 設定後は、グループのデバイス認証情報、プッシュ、セッション、すべてのコンピューターを「{name}」が管理します。アプリがグループのどのハブに接続しても、このハブに転送されます。 | 設定後は、グループのデバイス認証情報、プッシュ、セッション、すべてのコンピューターを「{name}」が管理します。アプリがグループのどの Persona サーバーに接続しても、このサーバーに転送されます。 |
| `admin-pages-peers.set_center_body_self` | en | Afterwards this hub manages the group's device credentials, push, sessions, and every computer. The app is routed to it whichever hub in the group it connects to. | Afterwards this Persona server manages the group's device credentials, push, sessions, and every computer. The app is routed to it whichever server in the group it connects to. |
|  | zh-Hans | 设置后，组内的设备凭据、推送、会话以及所有电脑将改由这台 hub 统一管理，App 无论连接组内哪台 hub 都会自动路由至它。 | 设置后，组内的设备凭据、推送、会话以及所有电脑将改由这台 Persona 服务器统一管理，App 无论连接组内哪台服务器都会自动路由至它。 |
|  | ja | 設定後は、グループのデバイス認証情報、プッシュ、セッション、すべてのコンピューターをこのハブが管理します。アプリがグループのどのハブに接続しても、このハブに転送されます。 | 設定後は、グループのデバイス認証情報、プッシュ、セッション、すべてのコンピューターをこの Persona サーバーが管理します。アプリがグループのどのサーバーに接続しても、このサーバーに転送されます。 |
| `admin-pages-peers.set_center_offline_hint` | en | Can't reach this hub. Wait until it's online | Can't reach this server. Wait until it's online |
|  | zh-Hans | 当前无法连接到这台 hub，请待其上线后再设置 | 当前无法连接到这台服务器，请待其上线后再设置 |
|  | ja | このハブに接続できません。オンラインになってから設定してください | このサーバーに接続できません。オンラインになってから設定してください |
| `admin-pages-peers.set_center_title_named` | zh-Hans | 将「{name}」设为中心 hub？ | 将「{name}」设为中心服务器？ |
| `admin-pages-peers.set_center_title_self` | en | Make this hub the primary? | Make this server the primary? |
|  | zh-Hans | 将这台 hub 设为中心 hub？ | 将这台服务器设为中心服务器？ |
|  | ja | このハブをメインにしますか？ | このサーバーをメインにしますか？ |
| `admin-pages-peers.set_unreachable_self` | en | Can't reach this hub. Try again when it's online. | Can't reach this server. Try again when it's online. |
|  | zh-Hans | 无法连接到这台 hub，请待其上线后重试。 | 无法连接到这台服务器，请待其上线后重试。 |
|  | ja | このハブに接続できません。オンラインになってから設定してください。 | このサーバーに接続できません。オンラインになってから設定してください。 |
| `admin-pages-peers.step_address` | en | 1. The other hub's address | 1. The other Persona server's address |
|  | zh-Hans | 1. 对方 hub 的地址 | 1. 对方 Persona 服务器的地址 |
|  | ja | 1. 相手のアドレス | 1. 相手の Persona サーバーのアドレス |
| `admin-pages-peers.step_code` | en | 2. The other hub's link code | 2. The other server's link code |
|  | zh-Hans | 2. 对方 hub 的互联码 | 2. 对方服务器的互联码 |
| `admin-pages-peers.subtitle` | en | Group this hub with others. A group has one primary hub, and the app is routed to it whichever hub it connects to. Both sides must confirm a link; discovered hubs never link on their own. | Group this Persona server with others. A group has one primary server, and the app is routed to it whichever server it connects to. Both sides must confirm a link; discovered servers never link on their own. |
|  | zh-Hans | 将这台 hub 与其他 hub 组成互联组。每个组只有一台中心 hub，App 无论连接组内哪台 hub 都会自动路由至中心 hub。互联需双方确认，自动发现的 hub 不会自行连接。 | 将这台 Persona 服务器与其他服务器组成互联组。每个组只有一台中心服务器，App 无论连接组内哪台服务器都会自动路由至中心服务器。互联需双方确认，自动发现的服务器不会自行连接。 |
|  | ja | ほかのハブとグループにします。グループのメインハブは1台だけで、アプリがどのハブに接続してもメインハブに転送されます。連携には双方の確認が必要で、見つかったハブが自動で連携することはありません。 | ほかの Persona サーバーとグループにします。グループのメインサーバーは1台だけで、アプリがどのサーバーに接続してもメインサーバーに転送されます。連携には双方の確認が必要で、見つかったサーバーが自動で連携することはありません。 |
| `admin-pages-peers.this_hub_tag` | en | This hub | This server |
|  | zh-Hans | 这台 hub | 这台服务器 |
|  | ja | このハブ | このサーバー |
| `admin-pages-peers.title` | en | Linked hubs | Linked servers |
|  | ja | ハブ連携 | サーバー連携 |
| `admin-pages-peers.tls_only` | ja | ハブ連携にはTLSが必要です | サーバー連携にはTLSが必要です |
| `admin-pages-peers.tls_only_body` | en | This hub has no TLS port yet, so it can't link to other hubs. Hubs always talk over TLS and check each other's public key fingerprint, even on a local network. | This Persona server has no TLS port yet, so it can't link to other servers. Persona servers always talk over TLS and check each other's public key fingerprint, even on a local network. |
|  | zh-Hans | 这台 hub 尚未开启 TLS 端口，无法与其他 hub 互联。即使在局域网内，hub 之间也始终通过 TLS 通信并校验对方的公钥指纹。 | 这台 Persona 服务器尚未开启 TLS 端口，无法与其他服务器互联。即使在局域网内，Persona 服务器之间也始终通过 TLS 通信并校验对方的公钥指纹。 |
|  | ja | このハブはまだTLSポートを開いていないため、連携できません。ハブ同士は必ずTLSでつながり、相手の公開鍵のフィンガープリントを確認します。ローカルネットワークでも同じです。 | この Persona サーバーはまだTLSポートを開いていないため、連携できません。Persona サーバー同士は必ずTLSでつながり、相手の公開鍵のフィンガープリントを確認します。ローカルネットワークでも同じです。 |
| `admin-pages-peers.via_other_hub` | en | Connected via another hub in the group | Connected via another server in the group |
|  | zh-Hans | 通过组内其他 hub 连接 | 通过组内其他服务器连接 |
|  | ja | グループのほかのハブ経由で接続中 | グループのほかのサーバー経由で接続中 |
| `admin-pages-published.audit_note` | en | Global pause, force-offline, and permanent deletion actions are written to the hub audit log and take effect immediately on the publishing origin. | Global pause, force-offline, and permanent deletion actions are written to the Persona server's audit log and take effect immediately on the publishing origin. |
|  | zh-Hans | 一键暂停、强制下线与永久删除操作均会写入中心审计日志，并立即在独立发布域名上生效。 | 一键暂停、强制下线与永久删除操作均会写入 Persona 服务器的审计日志，并立即在独立发布域名上生效。 |
|  | ja | 全体一時停止、強制オフライン、完全削除の操作はハブ監査ログに記録され、公開オリジン上で即時に反映されます。 | 全体一時停止、強制オフライン、完全削除の操作は Persona サーバーの監査ログに記録され、公開オリジン上で即時に反映されます。 |
| `admin-pages-published.disabled_detail` | en | Configure artifacts.public_origin in the hub config to enable static web publishing. | Configure artifacts.public_origin in the Persona server's config to enable static web publishing. |
|  | zh-Hans | 请在中心配置中设置 artifacts.public_origin 后再启用静态网页发布功能。 | 请在 Persona 服务器的配置中设置 artifacts.public_origin 后再启用静态网页发布功能。 |
|  | ja | 静的Web公開を有効にするには、ハブ設定で artifacts.public_origin を構成してください。 | 静的Web公開を有効にするには、Persona サーバーの設定で artifacts.public_origin を構成してください。 |
| `admin-pages-published.empty_detail` | en | Published static pages across owners on this hub will appear here without exposing their links. | Published static pages across owners on this Persona server will appear here without exposing their links. |
|  | zh-Hans | 此中心下各所有者的已发布静态网页元数据会显示在这里，后台不会暴露任何公开链接。 | 这台 Persona 服务器上各所有者的已发布静态网页元数据会显示在这里，后台不会暴露任何公开链接。 |
|  | ja | このハブ上の公開ページ一覧がリンクを含まない形でここに表示されます。 | この Persona サーバー上の公開ページ一覧がリンクを含まない形でここに表示されます。 |
| `admin-pages-published.managed_by_primary` | en | Managed on the primary hub | Managed on the primary server |
|  | zh-Hans | 由主中心统一管理 | 由中心服务器统一管理 |
|  | ja | プライマリハブで管理されています | メインサーバーで管理されています |
| `admin-pages-published.member_detail` | en | Published static pages are hosted and administered only on the primary hub. | Published static pages are hosted and administered only on the primary server. |
|  | zh-Hans | 静态网页发布仅在主中心托管与管理。 | 静态网页发布仅在中心服务器上托管与管理。 |
|  | ja | 公開静的ページはプライマリハブのみでホストおよび管理されます。 | 公開静的ページはメインサーバーのみでホストおよび管理されます。 |
| `admin-pages-published.no_links_note` | en | Hub administrators cannot view or decrypt published links, and cannot inspect saved page data keys or values. Only metadata, storage totals, and emergency takedown controls are shown here. | Persona server administrators cannot view or decrypt published links, and cannot inspect saved page data keys or values. Only metadata, storage totals, and emergency takedown controls are shown here. |
|  | zh-Hans | 中心管理员无法查看或解密任何公开链接，也无法查看网页数据的键和值，此处仅展示元数据、存储用量合计与应急下线控制。 | Persona 服务器管理员无法查看或解密任何公开链接，也无法查看网页数据的键和值，此处仅展示元数据、存储用量合计与应急下线控制。 |
|  | ja | ハブ管理者は公開リンクの閲覧・復号や、保存済みページデータのキーと値の閲覧ができません。ここではメタデータ、ストレージ合計、緊急停止操作のみを表示します。 | Persona サーバーの管理者は公開リンクの閲覧・復号や、保存済みページデータのキーと値の閲覧ができません。ここではメタデータ、ストレージ合計、緊急停止操作のみを表示します。 |
| `admin-pages-sharing.claim_err_authority_unavailable_next` | en | The hub could not reach the assistant responsible for this computer or verify its sharing authority. Wait for the assistant to come back online on Overview, then select Re-inspect. | The Persona server could not reach the assistant responsible for this computer or verify its sharing authority. Wait for the assistant to come back online on Overview, then select Re-inspect. |
|  | zh-Hans | hub 暂时无法联系到管理该电脑的助手或核验其分享权威。请在「概览」页等待助手恢复在线后点击「重新预览」。 | Persona 服务器暂时无法联系到管理该电脑的助手或核验其分享权威。请在「概览」页等待助手恢复在线后点击「重新预览」。 |
|  | ja | 担当アシスタントに接続できないか共有権限を確認できません。「概要」でアシスタントがオンラインになるのを待ってから「再プレビュー」を押してください。 | Persona サーバーが担当アシスタントに接続できないか、共有権限を確認できません。「概要」でアシスタントがオンラインになるのを待ってから「再プレビュー」を押してください。 |
| `admin-pages-sharing.claim_err_fallback_next` | en | Check the computer's connection and hub status, then select Re-inspect to try again. | Check the computer's connection and the Persona server's status, then select Re-inspect to try again. |
|  | zh-Hans | 请检查电脑连线和 hub 状态，然后点击「重新预览」重试。 | 请检查电脑连线和 Persona 服务器状态，然后点击「重新预览」重试。 |
|  | ja | コンピューターの接続とハブの状態を確認してから「再プレビュー」を押してください。 | コンピューターの接続と Persona サーバーの状態を確認してから「再プレビュー」を押してください。 |
| `admin-pages-sharing.claim_err_machine_offline_next` | en | This computer is offline or disconnected from the hub, so its transcript cannot be read. Make sure the computer is awake and Persona Link is connected, then select Re-inspect. | This computer is offline or disconnected from the Persona server, so its transcript cannot be read. Make sure the computer is awake and Persona Link is connected, then select Re-inspect. |
|  | ja | このコンピューターがオフラインかハブから切断されているため、記録を読み取れません。起動状態と Persona Link の接続を確認してから「再プレビュー」を押してください。 | このコンピューターがオフラインか Persona サーバーから切断されているため、記録を読み取れません。起動状態と Persona Link の接続を確認してから「再プレビュー」を押してください。 |
| `admin-pages-sharing.claim_err_manager_unsupported_next` | en | The assistant managing this computer runs an older or incompatible protocol version. Update the assistant and hub software, then select Re-inspect. | The assistant managing this computer runs an older or incompatible protocol version. Update the assistant and Persona server software, then select Re-inspect. |
|  | zh-Hans | 管理该电脑的助手版本过旧或协议不兼容。请更新助手与 hub 程序后点击「重新预览」。 | 管理该电脑的助手版本过旧或协议不兼容。请更新助手与 Persona 服务器程序后点击「重新预览」。 |
|  | ja | このコンピューターを管理するアシスタントのバージョンが古いかプロトコルが非互換です。アシスタントとハブを更新してから「再プレビュー」を押してください。 | このコンピューターを管理するアシスタントのバージョンが古いかプロトコルが非互換です。アシスタントと Persona サーバーを更新してから「再プレビュー」を押してください。 |
| `admin-pages-sharing.claim_err_member_hub_next` | en | This hub is a group member, so session ownership cannot be inspected or claimed here. Open Hub Admin on the primary hub instead. | This Persona server is a group member, so session ownership cannot be inspected or claimed here. Open Server admin on the primary server instead. |
|  | zh-Hans | 当前 hub 是组成员，无法在此核验或认领会话归属。请打开中心 hub 的管理后台操作。 | 当前 Persona 服务器是组成员，无法在此核验或认领会话归属。请打开中心服务器的管理后台操作。 |
|  | ja | このハブはグループメンバーのため、ここでは所有権の検証や帰属を行えません。メインハブの管理画面から操作してください。 | この Persona サーバーはグループメンバーのため、ここでは所有権の検証や帰属を行えません。メインサーバーの管理画面から操作してください。 |
| `admin-pages-sharing.claim_err_member_hub_title` | en | Claim sessions on the primary hub | Claim sessions on the primary server |
|  | zh-Hans | 请前往中心 hub 认领会话 | 请前往中心服务器认领会话 |
|  | ja | メインハブでセッションを帰属してください | メインサーバーでセッションを帰属してください |
| `admin-pages-sharing.claim_err_mesh_machine_unsupported_next` | en | Ownership can only be inspected for computers connected directly to this hub. Open Hub Admin on the hub that connects to this computer, or connect the computer directly to the primary hub. | Ownership can only be inspected for computers connected directly to this Persona server. Open Server admin on the Persona server that connects to this computer, or connect the computer directly to the primary server. |
|  | zh-Hans | 当前仅支持核验直连到本 hub 的电脑会话。请前往直连该电脑的 hub 管理后台操作，或将该电脑直接连到中心 hub。 | 当前仅支持核验直连到这台 Persona 服务器的电脑会话。请前往直连该电脑的 Persona 服务器的管理后台操作，或将该电脑直接连到中心服务器。 |
|  | ja | 所有権の検証はこのハブに直接接続されたコンピューターのみ対応しています。対象コンピューターが接続されているハブの管理画面を開くか、メインハブへ直接接続してください。 | 所有権の検証はこの Persona サーバーに直接接続されたコンピューターのみ対応しています。対象コンピューターが接続されている Persona サーバーの管理画面を開くか、メインサーバーへ直接接続してください。 |
| `admin-pages-sharing.claim_err_mesh_machine_unsupported_title` | en | Computers connected through another hub aren't supported | Computers connected through another Persona server aren't supported |
|  | zh-Hans | 通过其他 hub 连接的电脑暂不支持分享 | 通过其他 Persona 服务器连接的电脑暂不支持分享 |
|  | ja | 別のハブ経由で接続されたコンピューターは共有に未対応です | 別の Persona サーバー経由で接続されたコンピューターは共有に未対応です |
| `admin-pages-sharing.claim_err_not_found_next` | en | This session or owner could no longer be found on the hub. Close this dialog and refresh the session list. | This session or owner could no longer be found on the Persona server. Close this dialog and refresh the session list. |
|  | zh-Hans | hub 上已找不到此会话或所选所有者。请关闭此弹窗并刷新会话列表确认最新状态。 | Persona 服务器上已找不到此会话或所选所有者。请关闭此弹窗并刷新会话列表确认最新状态。 |
|  | ja | このセッションまたは所有者がハブ上に見つかりませんでした。ダイアログを閉じてセッション一覧を更新してください。 | このセッションまたは所有者が Persona サーバー上に見つかりませんでした。ダイアログを閉じてセッション一覧を更新してください。 |
| `admin-pages-sharing.managed_by_named` | en | Sharing ownership is managed by the primary hub "{name}" | Sharing ownership is managed by the primary server "{name}" |
|  | zh-Hans | 会话分享归属由中心 hub「{name}」管理 | 会话分享归属由中心服务器「{name}」管理 |
|  | ja | 共有所有権はメインハブ「{name}」が管理しています | 共有所有権はメインサーバー「{name}」が管理しています |
| `admin-pages-sharing.managed_by_primary` | en | Sharing ownership is managed by the primary hub | Sharing ownership is managed by the primary server |
|  | zh-Hans | 会话分享归属由中心 hub 管理 | 会话分享归属由中心服务器管理 |
|  | ja | 共有所有権はメインハブが管理しています | 共有所有権はメインサーバーが管理しています |
| `admin-pages-sharing.managers_footer` | en | On a single-owner hub with only the built-in assistant, binding happens automatically on first share or web publish (unless unbound here). On hubs with multiple owners or assistants, bind each assistant to a sharing owner once. Administrators never see shared bodies or link tokens. | On a single-owner Persona server with only the built-in assistant, binding happens automatically on first share or web publish (unless unbound here). On Persona servers with multiple owners or assistants, bind each assistant to a sharing owner once. Administrators never see shared bodies or link tokens. |
|  | zh-Hans | 仅有一个分享所有者且只有内置助手的 hub 会在首次分享或发布网页时自动完成绑定（管理员手动解除后除外）。存在多个所有者或多个助手时，请在此将每个助手绑定到对应的分享所有者。管理员始终看不到分享正文或链接密钥。 | 仅有一个分享所有者且只有内置助手的 Persona 服务器会在首次分享或发布网页时自动完成绑定（管理员手动解除后除外）。存在多个所有者或多个助手时，请在此将每个助手绑定到对应的分享所有者。管理员始终看不到分享正文或链接密钥。 |
|  | ja | 共有所有者が1名のみで組み込みアシスタントのみがあるハブでは、初回の共有または Web 公開時に自動で紐付けられます（ここで手動解除した場合を除く）。複数の所有者やアシスタントがある場合は、ここで各アシスタントを共有所有者に紐付けてください。管理者に共有本文やリンクトークンは表示されません。 | 共有所有者が1名のみで組み込みアシスタントのみがある Persona サーバーでは、初回の共有または Web 公開時に自動で紐付けられます（ここで手動解除した場合を除く）。複数の所有者やアシスタントがある場合は、ここで各アシスタントを共有所有者に紐付けてください。管理者に共有本文やリンクトークンは表示されません。 |
| `admin-pages-sharing.member_detail` | en | This hub is a member of a group. Owner identities, device enrollment, and session claiming are managed exclusively on the primary hub. Open the primary hub's admin page to manage owners or claim sessions. | This Persona server is a member of a group. Owner identities, device enrollment, and session claiming are managed exclusively on the primary server. Open the primary server's admin page to manage owners or claim sessions. |
|  | zh-Hans | 这台 hub 为组成员。分享所有者身份、设备登记与会话认领均由中心 hub 统一管理，请前往中心 hub 的管理后台操作。 | 这台 Persona 服务器为组成员。分享所有者身份、设备登记与会话认领均由中心服务器统一管理，请前往中心服务器的管理后台操作。 |
|  | ja | このハブはグループのメンバーです。共有所有者ID、デバイス登録、セッションの帰属はすべてメインハブで管理されます。操作するにはメインハブの管理画面を開いてください。 | この Persona サーバーはグループのメンバーです。共有所有者ID、デバイス登録、セッションの帰属はすべてメインサーバーで管理されます。操作するにはメインサーバーの管理画面を開いてください。 |
| `admin-pages-sharing.owner_name_hint` | en | Up to 120 characters. Used in Hub Admin to tell sharing owners apart. | Up to 120 characters. Used in Server admin to tell sharing owners apart. |
| `admin-pages-usage.footer` | en | The key lives only in the assistant's manager.json on the hub's machine (mode 0600); this page and the API never send it back, and it has to be typed again if the address changes. A read sends only read-only requests: for a relay, the account list and the stored allowances (refresh=false); with an API key, that key's own usage document. | The key lives only in the assistant's manager.json on the computer running the Persona server (mode 0600); this page and the API never send it back, and it has to be typed again if the address changes. A read sends only read-only requests: for a relay, the account list and the stored allowances (refresh=false); with an API key, that key's own usage document. |
|  | zh-Hans | Key 仅保存在 hub 机器上助手的 manager.json 文件中（权限 0600），此页面与接口均不会返回明文；更改地址后需重新输入 Key。hub 仅向网关发送只读请求：中转（账号池）模式仅读取账号列表和已缓存的额度（refresh=false）；API Key 模式仅读取该 Key 自身的用量数据。 | Key 仅保存在运行 Persona 服务器的电脑上助手的 manager.json 文件中（权限 0600），此页面与接口均不会返回明文；更改地址后需重新输入 Key。Persona 服务器仅向网关发送只读请求：中转（账号池）模式仅读取账号列表和已缓存的额度（refresh=false）；API Key 模式仅读取该 Key 自身的用量数据。 |
|  | ja | キーはハブのマシンにあるアシスタントの manager.json（権限 0600）にだけ保存され、このページや API から読み戻すことはできません。アドレスを変えたときは入力し直しが必要です。読み取りで送るのは読み取り専用のリクエストだけです。中継では 2 つ（アカウント一覧と保存済みの残量、refresh=false）、API キーでは、そのキー自身の利用状況の 1 つです。 | キーは Persona サーバーを動かしているコンピューターにあるアシスタントの manager.json（権限 0600）にだけ保存され、このページや API から読み戻すことはできません。アドレスを変えたときは入力し直しが必要です。読み取りで送るのは読み取り専用のリクエストだけです。中継では 2 つ（アカウント一覧と保存済みの残量、refresh=false）、API キーでは、そのキー自身の利用状況の 1 つです。 |
| `admin-pages-usage.subtitle` | en | Connect an account-pool gateway and merge the subscription allowances it has already read into the sidebar's usage bars. The hub only reads the numbers it has cached; it never makes the gateway ask upstream. | Connect an account-pool gateway and merge the subscription allowances it has already read into the sidebar's usage bars. The Persona server only reads the numbers it has cached; it never makes the gateway ask upstream. |
|  | zh-Hans | 接入账号池网关，将其已读取的订阅额度合并显示到侧边栏的用量条中。hub 仅读取网关缓存的数据，不会触发网关向上游发起刷新请求。 | 接入账号池网关，将其已读取的订阅额度合并显示到侧边栏的用量条中。Persona 服务器仅读取网关缓存的数据，不会触发网关向上游发起刷新请求。 |
|  | ja | アカウントプールのゲートウェイをつなぎ、すでに取得済みのサブスクリプション残量をサイドバーの使用量バーにまとめます。ハブはキャッシュされた数値を読むだけで、ゲートウェイに上流へ問い合わせさせることはありません。 | アカウントプールのゲートウェイをつなぎ、すでに取得済みのサブスクリプション残量をサイドバーの使用量バーにまとめます。Persona サーバーはキャッシュされた数値を読むだけで、ゲートウェイに上流へ問い合わせさせることはありません。 |
| `admin-pages-usage.url_hint_generic` | en | The hub sends GET to this full address and expects JSON with an accounts list (format in docs/server/usage-windows.md). | The Persona server sends GET to this full address and expects JSON with an accounts list (format in docs/server/usage-windows.md). |
|  | zh-Hans | hub 会向此完整地址发起 GET 请求，并要求返回包含 accounts 列表的 JSON 数据（格式详见 docs/server/usage-windows.md）。 | Persona 服务器会向此完整地址发起 GET 请求，并要求返回包含 accounts 列表的 JSON 数据（格式详见 docs/server/usage-windows.md）。 |
|  | ja | ハブはこの完全なアドレスに GET し、accounts 一覧を含む JSON を期待します（形式は docs/server/usage-windows.md）。 | Persona サーバーはこの完全なアドレスに GET し、accounts 一覧を含む JSON を期待します（形式は docs/server/usage-windows.md）。 |
| `admin-shell.change_primary` | ja | メインハブを変更 | メインサーバーを変更 |
| `admin-shell.hub_admin` | en | Hub admin | Server admin |
|  | zh-Hans | hub 管理 | 服务器管理 |
|  | ja | ハブ管理 | サーバー管理 |
| `admin-shell.restart_confirm_body` | en | The hub exits and systemd or Docker starts it again right away. Phones and the web disconnect for a few seconds; running agents aren't affected (they run on their own computers). | The Persona server exits and systemd or Docker starts it again right away. Phones and the web disconnect for a few seconds; running agents aren't affected (they run on their own computers). |
|  | zh-Hans | hub 退出后会由 systemd 或 Docker 立即重新启动。重启期间手机和网页端会断开几秒钟，但正在运行的 Agent 不受影响（它们运行在各自的电脑上）。 | Persona 服务器退出后会由 systemd 或 Docker 立即重新启动。重启期间手机和网页端会断开几秒钟，但正在运行的 Agent 不受影响（它们运行在各自的电脑上）。 |
|  | ja | ハブは終了し、systemdかDockerがすぐに起動し直します。再起動中はスマートフォンとWebが数秒間切断されますが、実行中のエージェントには影響しません（各コンピューターで動いています）。 | Persona サーバーは終了し、systemdかDockerがすぐに起動し直します。再起動中はスマートフォンとWebが数秒間切断されますが、実行中のエージェントには影響しません（各コンピューターで動いています）。 |
| `admin-shell.restart_confirm_title` | en | Restart the hub? | Restart the Persona server? |
|  | zh-Hans | 重启 hub？ | 重启 Persona 服务器？ |
|  | ja | ハブを再起動しますか？ | Persona サーバーを再起動しますか？ |
| `admin-shell.restart_hub` | en | Restart hub | Restart Persona server |
|  | zh-Hans | 重启 hub | 重启 Persona 服务器 |
|  | ja | ハブを再起動 | Persona サーバーを再起動 |
| `admin-shell.restart_manual` | en | {reasons}. Restart on the hub machine: systemctl --user restart personad, or docker compose restart hub. | {reasons}. Restart on the computer running the Persona server: systemctl --user restart personad, or docker compose restart hub. |
|  | zh-Hans | {reasons}。请在 hub 机器上运行以下命令重启：systemctl --user restart personad，或 docker compose restart hub。 | {reasons}。请在运行 Persona 服务器的电脑上执行以下命令重启：systemctl --user restart personad，或 docker compose restart hub。 |
|  | ja | {reasons}。ハブのマシンで再起動してください：systemctl --user restart personad、またはdocker compose restart hub。 | {reasons}。Persona サーバーを動かしているコンピューターで再起動してください：systemctl --user restart personad、またはdocker compose restart hub。 |
| `admin-shell.restarted` | en | Hub restarted | Persona server restarted |
|  | zh-Hans | hub 已重启 | Persona 服务器已重启 |
|  | ja | ハブを再起動しました | Persona サーバーを再起動しました |
| `admin-shell.restarting` | en | Restarting the hub… | Restarting the Persona server… |
|  | zh-Hans | 正在重启 hub… | 正在重启 Persona 服务器… |
|  | ja | ハブを再起動しています… | Persona サーバーを再起動しています… |
| `admin-shell.slow` | en | The hub isn't back yet | The Persona server isn't back yet |
|  | zh-Hans | hub 尚未恢复 | Persona 服务器尚未恢复 |
|  | ja | ハブがまだ戻っていません | Persona サーバーがまだ戻っていません |
| `admin-shell.slow_detail` | en | It's been 90 seconds. Check the logs on the hub machine: journalctl --user -u personad for the background service (it keeps its old name), docker compose logs hub for Docker. | It's been 90 seconds. Check the logs on the computer running the Persona server: journalctl --user -u personad for the background service (it keeps its old name), docker compose logs hub for Docker. |
|  | zh-Hans | 已等待 90 秒。请前往 hub 机器查看日志：后台服务（服务名沿用旧名）请运行 journalctl --user -u personad，Docker 部署请运行 docker compose logs hub。 | 已等待 90 秒。请前往运行 Persona 服务器的电脑查看日志：后台服务（服务名沿用旧名）请运行 journalctl --user -u personad，Docker 部署请运行 docker compose logs hub。 |
|  | ja | 90秒待ちました。ハブのマシンでログを確認してください。常駐サービス（サービス名は旧名のまま）はjournalctl --user -u personad、Dockerはdocker compose logs hubです。 | 90秒待ちました。Persona サーバーを動かしているコンピューターでログを確認してください。常駐サービス（サービス名は旧名のまま）はjournalctl --user -u personad、Dockerはdocker compose logs hubです。 |

## Computers pages

41 keys, 121 values.

| Key | | Before | After |
|---|---|---|---|
| `machines-addcomputer.linux_step_pair` | en | This hub doesn't know where its install script is. Install persona-link on that computer first, then paste this line in a terminal and press Enter. | This Persona server doesn't know where its install script is. Install persona-link on that computer first, then paste this line in a terminal and press Enter. |
|  | zh-Hans | 当前 hub 未配置安装脚本地址。请先在那台电脑上安装 persona-link，再在终端中粘贴以下命令并按回车键。 | 当前 Persona 服务器未配置安装脚本地址。请先在那台电脑上安装 persona-link，再在终端中粘贴以下命令并按回车键。 |
|  | ja | このハブはインストールスクリプトの場所を知りません。先にそのコンピューターにpersona-linkを入れてから、ターミナルに次の1行を貼り付けてReturnを押します。 | この Persona サーバーはインストールスクリプトの場所を知りません。先にそのコンピューターにpersona-linkを入れてから、ターミナルに次の1行を貼り付けてReturnを押します。 |
| `machines-alerts.build_hub` | en | Hub's build | Persona server's build |
|  | zh-Hans | hub 的版本 | Persona 服务器的版本 |
|  | ja | hub のビルド | Persona サーバーのビルド |
| `machines-alerts.build_hub_unknown` | en | The hub's build isn't known here, so only this computer's is shown. | The Persona server's build isn't known here, so only this computer's is shown. |
|  | zh-Hans | 当前无法获取 hub 版本，仅显示这台电脑的版本。 | 当前无法获取 Persona 服务器版本，仅显示这台电脑的版本。 |
|  | ja | hub のビルドが分からないため、このコンピュータのビルドだけを表示しています。 | Persona サーバーのビルドが分からないため、このコンピューターのビルドだけを表示しています。 |
| `machines-alerts.build_newer` | en | This computer's build is {gap} newer than the hub's. | This computer's build is {gap} newer than the Persona server's. |
|  | zh-Hans | 这台电脑的版本比 hub 新 {gap}。 | 这台电脑的版本比 Persona 服务器新 {gap}。 |
|  | ja | このコンピュータのビルドは hub より {gap} 新しいです。 | このコンピューターのビルドは Persona サーバーより {gap} 新しいです。 |
| `machines-alerts.build_older` | en | This computer's build is {gap} older than the hub's. | This computer's build is {gap} older than the Persona server's. |
|  | zh-Hans | 这台电脑的版本比 hub 早 {gap}。 | 这台电脑的版本比 Persona 服务器早 {gap}。 |
|  | ja | このコンピュータのビルドは hub より {gap} 古いです。 | このコンピューターのビルドは Persona サーバーより {gap} 古いです。 |
| `machines-alerts.check_auth_1` | en | Open Persona Link on that computer and check it's still paired with this hub. | Open Persona Link on that computer and check it's still paired with this Persona server. |
|  | zh-Hans | 在该电脑上打开 Persona Link，确认它仍与此 hub 处于配对状态。 | 在该电脑上打开 Persona Link，确认它仍与此 Persona 服务器处于配对状态。 |
|  | ja | そのコンピュータで Persona Link を開き、この hub とペアリングされたままか確認してください。 | そのコンピューターで Persona Link を開き、この Persona サーバーとペアリングされたままか確認してください。 |
| `machines-alerts.check_auth_2` | en | If it was paired again or the hub's address changed, pair it again with Add computer under Resources. | If it was paired again or the Persona server's address changed, pair it again with Add computer under Resources. |
|  | zh-Hans | 如果它曾重新配对或 hub 地址已变更，请在「资源」页面点击「添加电脑」重新配对。 | 如果它曾重新配对或 Persona 服务器地址已变更，请在「资源」页面点击「添加电脑」重新配对。 |
|  | ja | ペアリングし直した場合や hub のアドレスが変わった場合は、コンピュータのページの「コンピュータを追加」からもう一度ペアリングしてください。 | ペアリングし直した場合や Persona サーバーのアドレスが変わった場合は、コンピューターのページの「コンピューターを追加」からもう一度ペアリングしてください。 |
| `machines-alerts.check_auth_3` | en | For a computer reached over SSH: check the hub machine's key is still in its authorized keys. | For a computer reached over SSH: check its authorized keys still include the key of the computer running the Persona server. |
|  | zh-Hans | 通过 SSH 连接的电脑：请确认 hub 所在电脑的密钥仍在它的授权密钥列表中。 | 通过 SSH 连接的电脑：请确认运行 Persona 服务器的电脑的密钥仍在它的授权密钥列表中。 |
|  | ja | SSH で接続しているコンピュータの場合：hub のマシンの鍵がまだ許可されているか確認してください。 | SSH で接続しているコンピューターの場合：Persona サーバーを動かしているコンピューターの鍵がまだ許可されているか確認してください。 |
| `machines-alerts.check_link_offline_1` | en | Persona Link on that computer isn't connected to the hub. | Persona Link on that computer isn't connected to the Persona server. |
|  | zh-Hans | 这台电脑上的 Persona Link 未连接到 hub。 | 这台电脑上的 Persona Link 未连接到 Persona 服务器。 |
|  | ja | そのコンピュータの Persona Link が hub につながっていません。 | そのコンピューターの Persona Link が Persona サーバーにつながっていません。 |
| `machines-alerts.check_version_1` | en | Persona on this computer can't work with the hub's version. | Persona on this computer can't work with the Persona server's version. |
|  | zh-Hans | 这台电脑上的 Persona 与当前 hub 版本不兼容。 | 这台电脑上的 Persona 与当前 Persona 服务器版本不兼容。 |
|  | ja | このコンピュータの Persona は hub のバージョンと互換性がありません。 | このコンピューターの Persona は Persona サーバーのバージョンと互換性がありません。 |
| `machines-alerts.deploy_still_mismatch` | en | The update ended but the build still doesn't match the hub's. | The update ended but the build still doesn't match the Persona server's. |
|  | zh-Hans | 更新已结束，但版本仍与 hub 不一致。 | 更新已结束，但版本仍与 Persona 服务器不一致。 |
|  | ja | 更新は終わりましたが、ビルドがまだ hub と一致しません。 | 更新は終わりましたが、ビルドがまだ Persona サーバーと一致しません。 |
| `machines-alerts.mismatch_resolved` | en | Persona on this computer is now the same deployment as the hub. | Persona on this computer is now the same deployment as the Persona server. |
|  | zh-Hans | 这台电脑上的 Persona 现已与 hub 版本一致。 | 这台电脑上的 Persona 现已与 Persona 服务器版本一致。 |
|  | ja | このコンピュータの Persona は hub と同じデプロイになりました。 | このコンピューターの Persona は Persona サーバーと同じデプロイになりました。 |
| `machines-alerts.mismatch_why` | en | Persona on this computer isn't the same deployment as the hub. Features may not line up and new ones won't work here until it's redeployed to match. | Persona on this computer isn't the same deployment as the Persona server. Features may not line up and new ones won't work here until it's redeployed to match. |
|  | zh-Hans | 这台电脑上的 Persona 与 hub 版本不一致，可能导致功能不兼容或无法使用新功能。重新部署即可与 hub 保持同步。 | 这台电脑上的 Persona 与 Persona 服务器版本不一致，可能导致功能不兼容或无法使用新功能。重新部署即可与 Persona 服务器保持同步。 |
|  | ja | このコンピュータの Persona は hub と同じデプロイではありません。機能が合わなかったり新機能が使えなかったりするため、再デプロイして hub に合わせます。 | このコンピューターの Persona は Persona サーバーと同じデプロイではありません。機能が合わなかったり新機能が使えなかったりするため、再デプロイして Persona サーバーに合わせます。 |
| `machines-allowedcomputerapps.revoke_unsupported` | en | This hub version cannot safely revoke saved approvals. You can view them; update the hub to revoke them. | This version of the Persona server cannot safely revoke saved approvals. You can view them; update the Persona server to revoke them. |
|  | zh-Hans | 当前版本的 hub 无法安全撤销已保存的授权。你仍可查看授权列表；如需撤销，请先更新 hub。 | 当前版本的 Persona 服务器无法安全撤销已保存的授权。你仍可查看授权列表；如需撤销，请先更新 Persona 服务器。 |
|  | ja | このバージョンのハブでは保存された許可を安全に取り消せません。確認は可能です。取り消すにはハブを更新してください。 | このバージョンの Persona サーバーでは保存された許可を安全に取り消せません。確認は可能です。取り消すには Persona サーバーを更新してください。 |
| `machines-browserlogins.privacy` | en | Only sites and counts are listed, never cookie contents. An imported file is read in this page, and only the sites you check go through the hub straight to this Mac. The hub doesn't keep them, and the assistant can't see or export them. | Only sites and counts are listed, never cookie contents. An imported file is read in this page, and only the sites you check go through the Persona server straight to this Mac. The Persona server doesn't keep them, and the assistant can't see or export them. |
|  | zh-Hans | 仅列出网站名称和数量，不显示 cookie 内容。导入的文件会在本页面解析，只有你勾选的网站才会经 hub 直接发送至这台 Mac；hub 不会保存，助手也无法查看或导出。 | 仅列出网站名称和数量，不显示 cookie 内容。导入的文件会在本页面解析，只有你勾选的网站才会经 Persona 服务器直接发送至这台 Mac；Persona 服务器不会保存，助手也无法查看或导出。 |
|  | ja | サイトと件数だけを表示し、Cookieの内容は表示しません。インポートしたファイルはこのページ内で解析され、チェックしたサイトだけがハブ経由でこのMacに直接送られます。ハブには保存されず、アシスタントは閲覧もエクスポートもできません。 | サイトと件数だけを表示し、Cookieの内容は表示しません。インポートしたファイルはこのページ内で解析され、チェックしたサイトだけが Persona サーバー経由でこのMacに直接送られます。Persona サーバーには保存されず、アシスタントは閲覧もエクスポートもできません。 |
| `machines-files.sensitive_hub_config` | en | Persona Hub / Node config | Config for the Persona server or Persona on this computer |
|  | zh-Hans | Persona Hub / Node 配置 | Persona 服务器或这台电脑上 Persona 的配置 |
|  | ja | Persona Hub / Node 設定 | Persona サーバーまたはこのコンピューターの Persona の設定 |
| `machines-machinedetail.belongs_to_hub` | en | On hub “{hub}” | On Persona server “{hub}” |
|  | zh-Hans | 属于 hub「{hub}」 | 属于 Persona 服务器「{hub}」 |
|  | ja | ハブ「{hub}」に所属 | Persona サーバー「{hub}」に所属 |
| `machines-machinedetail.machine_switch_link_body_what` | en | Persona installs Persona Link on this computer over its current SSH connection, so the computer connects to the hub by itself, also from other networks. | Persona installs Persona Link on this computer over its current SSH connection, so the computer connects to the Persona server by itself, also from other networks. |
|  | zh-Hans | Persona 将通过当前的 SSH 连接在这台电脑上安装 Persona Link。完成后电脑会自动连接 hub，在其他网络环境下也能正常连接。 | Persona 将通过当前的 SSH 连接在这台电脑上安装 Persona Link。完成后电脑会自动连接 Persona 服务器，在其他网络环境下也能正常连接。 |
|  | ja | Personaが現在のSSH接続を使って、このコンピューターにPersona Linkをインストールします。以後、コンピューターはほかのネットワークからでも自分でハブに接続します。 | Personaが現在のSSH接続を使って、このコンピューターにPersona Linkをインストールします。以後、コンピューターはほかのネットワークからでも自分で Persona サーバーに接続します。 |
| `machines-machinedetail.machine_switch_link_intro` | en | Connected over SSH. With Persona Link, this computer connects to the hub by itself, also from other networks. | Connected over SSH. With Persona Link, this computer connects to the Persona server by itself, also from other networks. |
|  | zh-Hans | 当前通过 SSH 连接。切换到 Persona Link 后，这台电脑会自动连接 hub，更换网络后也能保持连接。 | 当前通过 SSH 连接。切换到 Persona Link 后，这台电脑会自动连接 Persona 服务器，更换网络后也能保持连接。 |
|  | ja | SSHで接続しています。Persona Linkにすると、このコンピューターはほかのネットワークからでも自分でハブに接続します。 | SSHで接続しています。Persona Linkにすると、このコンピューターはほかのネットワークからでも自分で Persona サーバーに接続します。 |
| `machines-machinedetail.machine_switch_link_succeeded` | en | Switched to Persona Link. This computer now connects to the hub by itself. | Switched to Persona Link. This computer now connects to the Persona server by itself. |
|  | zh-Hans | 已切换至 Persona Link，这台电脑现将自动连接到 hub。 | 已切换至 Persona Link，这台电脑现将自动连接到 Persona 服务器。 |
|  | ja | Persona Linkに切り替えました。このコンピューターは自分でハブに接続するようになりました。 | Persona Linkに切り替えました。このコンピューターは自分で Persona サーバーに接続するようになりました。 |
| `machines-machinedetail.machine_switch_link_why_hub_old` | en | The hub needs an update before it can switch computers. | The Persona server needs an update before it can switch computers. |
|  | zh-Hans | hub 需要更新后才能切换电脑。 | Persona 服务器需要更新后才能切换电脑。 |
|  | ja | コンピューターを切り替えるには、ハブを更新する必要があります。 | コンピューターを切り替えるには、Persona サーバーを更新する必要があります。 |
| `machines-machinedetail.machine_switch_link_why_hub_unanswered` | en | The hub didn't answer for an hour, so the switch couldn't be undone. | The Persona server didn't answer for an hour, so the switch couldn't be undone. |
|  | zh-Hans | hub 在 1 小时内未响应，因此无法回退此次切换。 | Persona 服务器在 1 小时内未响应，因此无法回退此次切换。 |
|  | ja | ハブが1時間応答しなかったため、切り替えを元に戻せませんでした。 | Persona サーバーが1時間応答しなかったため、切り替えを元に戻せませんでした。 |
| `machines-machinedetail.machine_switch_link_why_link_unavailable` | en | The hub doesn't take Persona Link connections yet. Turn on its TLS port or give it an https address first, under Network & access on the hub's admin page. | The Persona server doesn't take Persona Link connections yet. Turn on its TLS port or give it an https address first, under Server admin › Network & access. |
|  | zh-Hans | hub 尚未启用 Persona Link 连接。请先在 hub 管理页面的「网络与访问」中开启 TLS 端口或配置 https 地址。 | Persona 服务器尚未启用 Persona Link 连接。请先在「服务器管理 › 网络与访问」中开启 TLS 端口或配置 https 地址。 |
|  | ja | ハブはまだPersona Linkの接続を受け付けていません。先にハブの管理ページの「ネットワークとアクセス」で、TLSポートを有効にするかhttpsのアドレスを設定してください。 | Persona サーバーはまだPersona Linkの接続を受け付けていません。先に「サーバー管理 › ネットワークとアクセス」で、TLSポートを有効にするかhttpsのアドレスを設定してください。 |
| `machines-machinedetail.machine_switch_link_why_no_package` | en | The hub has no Persona Link build for this computer's system. | The Persona server has no Persona Link build for this computer's system. |
|  | zh-Hans | hub 中没有适用于该电脑系统的 Persona Link 安装包。 | Persona 服务器中没有适用于该电脑系统的 Persona Link 安装包。 |
|  | ja | このコンピューターのシステム向けのPersona Linkがハブにありません。 | このコンピューターのシステム向けのPersona Linkが Persona サーバーにありません。 |
| `machines-machinedetail.not_found_detail` | en | The hub's config has no “{id}”. It may have been removed or renamed. | The Persona server's config has no “{id}”. It may have been removed or renamed. |
|  | zh-Hans | hub 配置中不存在「{id}」，可能已被移除或重命名。 | Persona 服务器配置中不存在「{id}」，可能已被移除或重命名。 |
|  | ja | ハブの設定に「{id}」がありません。削除されたか、名前が変更された可能性があります。 | Persona サーバーの設定に「{id}」がありません。削除されたか、名前が変更された可能性があります。 |
| `machines-machinedetail.persona_sessions_hint` | en | For all computers on this hub, show only sessions started or branched by Persona in Agents and History. | For all computers on this Persona server, show only sessions started or branched by Persona in Agents and History. |
|  | zh-Hans | 适用于此 Hub 上的所有机器。在 Agents 和历史记录中，仅显示 Persona 启动或派生的会话。 | 适用于此 Persona 服务器上的所有电脑。在 Agents 和历史记录中，仅显示 Persona 启动或派生的会话。 |
|  | ja | このハブのすべてのコンピューターで、Persona が開始または分岐したセッションだけを Agents と履歴に表示します。 | この Persona サーバーのすべてのコンピューターで、Persona が開始または分岐したセッションだけを Agents と履歴に表示します。 |
| `machines-machinedetail.route_hint` | en | How the hub reaches this computer | How the Persona server reaches this computer |
|  | zh-Hans | hub 连接到这台电脑的方式 | Persona 服务器连接到这台电脑的方式 |
|  | ja | ハブがこのコンピューターに接続する経路 | Persona サーバーがこのコンピューターに接続する経路 |
| `machines-machinedetail.unreachable` | en | The hub can't reach this computer | The Persona server can't reach this computer |
|  | zh-Hans | hub 无法连接这台电脑 | Persona 服务器无法连接这台电脑 |
|  | ja | ハブがこのコンピューターに接続できません | Persona サーバーがこのコンピューターに接続できません |
| `machines-network.old_hub` | en | Update the hub to run machine network diagnostics. | Update the Persona server to run computer network diagnostics. |
|  | zh-Hans | 需要更新 hub 才能运行机器网络诊断。 | 需要更新 Persona 服务器才能运行电脑网络诊断。 |
|  | ja | マシンのネットワーク診断を実行するには、ハブを更新してください。 | コンピューターのネットワーク診断を実行するには、Persona サーバーを更新してください。 |
| `machines-services.old_hub` | en | Update the hub to inspect services and containers. | Update the Persona server to inspect services and containers. |
|  | zh-Hans | 请先更新 hub，再查看服务与容器。 | 请先更新 Persona 服务器，再查看服务与容器。 |
|  | ja | サービスとコンテナを確認するには、hub を更新してください。 | サービスとコンテナを確認するには、Persona サーバーを更新してください。 |
| `machines-ssh.hint` | en | Use an SSH host alias already set up on the hub. The hub must be able to sign in without a prompt. | Use an SSH host alias already set up on the computer running the Persona server. The Persona server must be able to sign in without a prompt. |
|  | zh-Hans | 使用 Hub 上已配置的 SSH 主机别名。Hub 需要能够直接登录，无需手动操作。 | 使用运行 Persona 服务器的电脑上已配置的 SSH 主机别名。Persona 服务器需要能够直接登录，无需手动操作。 |
|  | ja | Hub で設定済みの SSH ホストの別名を使います。入力を求められずに Hub からログインできる必要があります。 | Persona サーバーを動かしているコンピューターで設定済みの SSH ホストの別名を使います。入力を求められずに Persona サーバーからログインできる必要があります。 |
| `machines-storage.err_hub_outdated` | en | This hub does not support the storage API yet. | This Persona server does not support the storage API yet. |
|  | zh-Hans | 当前 hub 版本暂不支持存储 API。 | 当前 Persona 服务器版本暂不支持存储 API。 |
|  | ja | この Hub はストレージ API に未対応です。 | この Persona サーバーはストレージ API に未対応です。 |
| `machines-storage.git_err_unsupported` | en | This hub or manager version does not support Git workspace storage inspection yet. | This version of the Persona server or manager does not support Git workspace storage inspection yet. |
|  | zh-Hans | 当前 Hub 或 Manager 版本暂不支持 Git 工作区存储盘点。 | 当前 Persona 服务器或 Manager 版本暂不支持 Git 工作区存储盘点。 |
|  | ja | この Hub または Manager のバージョンは Git ワークスペースストレージの確認に未対応です。 | この Persona サーバーまたは Manager のバージョンは Git ワークスペースストレージの確認に未対応です。 |
| `machines-storage.git_idle_offline` | en | This computer is offline. Click Inspect Git storage to view saved mirror settings recorded on the server. | This computer is offline. Click Inspect Git storage to view saved mirror settings recorded on the Persona server. |
|  | zh-Hans | 这台电脑当前离线。点击「盘点 Git 存储」可查看服务端已记录的镜像配置。 | 这台电脑当前离线。点击「盘点 Git 存储」可查看 Persona 服务器已记录的镜像配置。 |
|  | ja | このコンピューターはオフラインです。「Git ストレージを確認」をクリックするとサーバーに保存されたミラー設定を表示できます。 | このコンピューターはオフラインです。「Git ストレージを確認」をクリックすると Persona サーバーに保存されたミラー設定を表示できます。 |
| `machines-storage.git_skip_not_on_disk` | zh-Hans | 服务端保留了镜像配置，但磁盘上无本地缓存 | 已保存镜像配置，但磁盘上无本地缓存 |
| `machines-storage.git_skip_persistence_failed` | en | Removed on disk, but failed to update server record | Removed on disk, but failed to update the Persona server's record |
|  | zh-Hans | 磁盘已移除，但更新服务端记录失败 | 磁盘已移除，但更新 Persona 服务器记录失败 |
|  | ja | ディスクからは削除されましたが、サーバー記録の更新に失敗しました | ディスクからは削除されましたが、Persona サーバーの記録の更新に失敗しました |
| `machines-storage.git_skip_store_unavailable` | en | Server storage is temporarily unavailable | Persona server storage is temporarily unavailable |
|  | zh-Hans | 服务端数据库暂不可用 | Persona 服务器数据库暂不可用 |
|  | ja | サーバーのデータベースが一時的に利用できません | Persona サーバーのデータベースが一時的に利用できません |
| `machines-toolchain.unavailable_old_hub` | en | This hub does not support toolchain profiling yet. Update the hub to view a computer's environment. | This Persona server does not support toolchain profiling yet. Update the Persona server to view a computer's environment. |
|  | zh-Hans | 当前 hub 暂不支持工具链检测，更新 hub 后即可查看电脑环境。 | 当前 Persona 服务器暂不支持工具链检测，更新 Persona 服务器后即可查看电脑环境。 |
|  | ja | このハブはまだツールチェーン調査に対応していません。ハブを更新してください。 | この Persona サーバーはまだツールチェーン調査に対応していません。Persona サーバーを更新してください。 |
| `machines-usage.old_hub` | en | Deploy a newer hub to see this computer's token usage here. | Update the Persona server to see this computer's token usage here. |
|  | zh-Hans | 更新至新版 hub 后，此处将显示这台电脑的 Token 用量。 | 更新至新版 Persona 服务器后，此处将显示这台电脑的 Token 用量。 |
|  | ja | 新しい hub をデプロイすると、このコンピュータのトークン使用量がここに表示されます。 | Persona サーバーを更新すると、このコンピューターのトークン使用量がここに表示されます。 |
| `machines-usagemap.err_hub_outdated` | en | Update the hub to see disk maps. | Update the Persona server to see disk maps. |
|  | zh-Hans | 请先更新 hub，再查看磁盘地图。 | 请先更新 Persona 服务器，再查看磁盘地图。 |
|  | ja | ディスクマップを見るには hub をアップデートしてください。 | ディスクマップを見るには Persona サーバーをアップデートしてください。 |
| `node-health.old_hub` | en | This hub version doesn't support the self-check yet. Update the hub to see it here | This Persona server version doesn't support the self-check yet. Update the Persona server to see it here |
|  | zh-Hans | 当前 hub 版本暂不支持自检，更新 hub 后即可在此查看 | 当前 Persona 服务器版本暂不支持自检，更新 Persona 服务器后即可在此查看 |
|  | ja | このハブのバージョンはまだセルフチェックに対応していません。ハブを更新すると、ここで確認できます | この Persona サーバーのバージョンはまだセルフチェックに対応していません。Persona サーバーを更新すると、ここで確認できます |

## Shared messages (connection, requests, updates, extensions, to-dos)

67 keys, 197 values.

| Key | | Before | After |
|---|---|---|---|
| `lib-add-computer.err_mesh_member` | en | This hub is a member of a group. Add computers on the primary hub. | This Persona server is a member server in a group, so add computers on the group's primary server. |
|  | zh-Hans | 当前 hub 是成员 hub，请前往中心 hub 添加电脑。 | 当前 Persona 服务器是成员服务器，请前往中心服务器添加电脑。 |
|  | ja | このハブはグループのメンバーハブです。メインハブでコンピューターを追加してください。 | この Persona サーバーはグループのメンバーサーバーなので、メインサーバーでコンピューターを追加してください。 |
| `lib-add-computer.err_tls_required` | en | The hub hasn't turned on secure connections, so computers can't connect. Turn them on in the hub's admin page › Network, then try again. | The Persona server hasn't turned on secure connections, so computers can't connect. Turn them on in Server admin › Network, then try again. |
|  | zh-Hans | hub 尚未开启安全连接，电脑无法接入。请前往 hub 的「管理界面 › 网络」开启安全连接后重试。 | Persona 服务器尚未开启安全连接，电脑无法接入。请前往「服务器管理 › 网络」开启安全连接后重试。 |
|  | ja | ハブで安全な接続がオンになっていないため、コンピューターが接続できません。ハブの管理画面 › ネットワークで安全な接続をオンにしてから再試行してください。 | Persona サーバーで安全な接続がオンになっていないため、コンピューターが接続できません。サーバー管理 › ネットワークで安全な接続をオンにしてから再試行してください。 |
| `lib-agent-archives.archived_close_unknown` | en | Archived “{title}”. The hub didn't say whether it closed | Archived “{title}”. The Persona server didn't say whether it closed |
|  | zh-Hans | 已归档「{title}」，但 hub 未返回其是否已关闭。 | 已归档「{title}」，但 Persona 服务器未返回其是否已关闭。 |
|  | ja | 「{title}」をアーカイブしました。閉じたかどうか hub から返答がありません | 「{title}」をアーカイブしました。閉じたかどうか Persona サーバーから返答がありません |
| `lib-agent-archives.close_upgrade` | en | Update the hub's assistant to close agents and archive their sessions. | Update the Persona server's assistant to close agents and archive their sessions. |
|  | zh-Hans | 更新 hub 的助手后即可关闭 Agent 并归档其会话。 | 更新 Persona 服务器的助手后即可关闭 Agent 并归档其会话。 |
|  | ja | エージェントを閉じてセッションをアーカイブするには、ハブのアシスタントを更新してください。 | エージェントを閉じてセッションをアーカイブするには、Persona サーバーのアシスタントを更新してください。 |
| `lib-agent-archives.upgrade` | en | Update the hub's assistant to archive sessions. | Update the Persona server's assistant to archive sessions. |
|  | zh-Hans | 更新 hub 的助手后即可归档会话。 | 更新 Persona 服务器的助手后即可归档会话。 |
|  | ja | セッションをアーカイブするには、ハブのアシスタントを更新してください。 | セッションをアーカイブするには、Persona サーバーのアシスタントを更新してください。 |
| `lib-api.cant_reach_hub` | en | Can't reach the hub | Can't reach the Persona server |
|  | zh-Hans | 无法连接 hub | 无法连接 Persona 服务器 |
|  | ja | ハブに接続できません | Persona サーバーに接続できません |
| `lib-api.hub_no_response` | en | The hub took too long to answer. It may be restarting, or the network may be down. Try again in a moment. | The Persona server took too long to answer. It may be restarting, or the network may be down. Try again in a moment. |
|  | zh-Hans | hub 长时间未响应，可能正在重启或网络连接中断，请稍后重试。 | Persona 服务器长时间未响应，可能正在重启或网络连接中断，请稍后重试。 |
|  | ja | ハブの応答がありません。再起動中か、ネットワークがつながっていない可能性があります。しばらくしてからもう一度お試しください。 | Persona サーバーの応答がありません。再起動中か、ネットワークがつながっていない可能性があります。しばらくしてからもう一度お試しください。 |
| `lib-api.not_found` | en | Content not found, or this version doesn't support this feature. Refresh the page or check for updates to the hub and your computer's software. ({detail}) | Content not found, or this version doesn't support this feature. Refresh the page or check for updates to the Persona server and your computer's software. ({detail}) |
|  | zh-Hans | 未找到相关内容，或当前版本不支持此功能。请刷新页面，或检查 hub 及电脑端是否需要更新。（{detail}） | 未找到相关内容，或当前版本不支持此功能。请刷新页面，或检查 Persona 服务器及电脑端是否需要更新。（{detail}） |
|  | ja | 内容が見つからないか、現在のバージョンがこの機能に対応していません。ページを再読み込みするか、ハブとコンピューター側の更新を確認してください。（{detail}） | 内容が見つからないか、現在のバージョンがこの機能に対応していません。ページを再読み込みするか、Persona サーバーとコンピューター側の更新を確認してください。（{detail}） |
| `lib-api.server_error` | en | The service ran into a problem. Try again later. If it keeps failing, check that the hub is running properly. ({detail}) | The service ran into a problem. Try again later. If it keeps failing, check that the Persona server is running properly. ({detail}) |
|  | zh-Hans | 服务出现异常，请稍后重试。若持续失败，请检查 hub 是否正常运行。（{detail}） | 服务出现异常，请稍后重试。若持续失败，请检查 Persona 服务器是否正常运行。（{detail}） |
|  | ja | サービスで問題が発生しました。しばらくしてから再試行してください。解決しない場合は、ハブが正常に動作しているか確認してください。（{detail}） | サービスで問題が発生しました。しばらくしてから再試行してください。解決しない場合は、Persona サーバーが正常に動作しているか確認してください。（{detail}） |
| `lib-connection.not_done_hub` | en | Can't reach the hub. That didn't go through | Can't reach the Persona server. That didn't go through |
|  | zh-Hans | 无法连接 hub，刚才的操作未能生效 | 无法连接 Persona 服务器，刚才的操作未能生效 |
|  | ja | ハブに接続できません。今の操作は反映されていません | Persona サーバーに接続できません。今の操作は反映されていません |
| `lib-connection.online` | en | Connected to the hub | Connected to the Persona server |
|  | zh-Hans | 已连接 hub | 已连接 Persona 服务器 |
|  | ja | ハブに接続済み | Persona サーバーに接続済み |
| `lib-connection.restarting` | en | Hub is updating… | The Persona server is updating… |
|  | zh-Hans | hub 正在更新… | Persona 服务器正在更新… |
|  | ja | ハブを更新中… | Persona サーバーを更新中… |
| `lib-connection.restarting_detail` | en | The hub is restarting (a new version or a planned restart). It drops for a moment and reconnects on its own. | The Persona server is restarting (a new version or a planned restart). It drops for a moment and reconnects on its own. |
|  | zh-Hans | hub 正在重启（版本更新或计划内重启），连接会短暂中断，重启完成后将自动重连。 | Persona 服务器正在重启（版本更新或计划内重启），连接会短暂中断，重启完成后将自动重连。 |
|  | ja | ハブが再起動しています（新しいバージョンへの更新、または計画的な再起動）。しばらく切断され、終わると自動で接続します。 | Persona サーバーが再起動しています（新しいバージョンへの更新、または計画的な再起動）。しばらく切断され、終わると自動で接続します。 |
| `lib-connection.unreachable_detail` | en | The network is up, but the hub can't be reached (its computer may be off, asleep or offline). It keeps retrying on its own. | The network is up, but the Persona server can't be reached (the computer running it may be off, asleep or offline). It keeps retrying on its own. |
|  | zh-Hans | 当前网络正常，但无法连接 hub（所在机器可能已关机、进入休眠状态或断网）。系统将持续自动重试。 | 当前网络正常，但无法连接 Persona 服务器（运行 Persona 服务器的电脑可能已关机、进入休眠状态或断网）。系统将持续自动重试。 |
|  | ja | ネットワークはありますが、ハブに接続できません（ハブのコンピューターが電源オフ、スリープ、またはオフラインの可能性があります）。自動で再試行し続けます。 | ネットワークはありますが、Persona サーバーに接続できません（Persona サーバーを動かしているコンピューターが電源オフ、スリープ、またはオフラインの可能性があります）。自動で再試行し続けます。 |
| `lib-connectors.imessage_ai_off` | en | Not handed to Persona now: nothing syncs, nothing goes to the inbox, and the assistant can't read it. What the hub kept before is still there and can be deleted. | Not handed to Persona now: nothing syncs, nothing goes to the inbox, and the assistant can't read it. What the Persona server kept before is still there and can be deleted. |
|  | zh-Hans | 当前不交由 Persona 处理：不会同步数据，不进入收件箱，助手也无法读取。hub 上此前已保存的数据仍会保留，你可以手动删除。 | 当前不交由 Persona 处理：不会同步数据，不进入收件箱，助手也无法读取。Persona 服务器上此前已保存的数据仍会保留，你可以手动删除。 |
|  | ja | 現在はPersonaに任せていません：同期せず、受信トレイにも入らず、アシスタントは読めません。以前ハブに保存されたものは残っており、削除できます。 | 現在はPersonaに任せていません：同期せず、受信トレイにも入らず、アシスタントは読めません。以前 Persona サーバーに保存されたものは残っており、削除できます。 |
| `lib-connectors.imessage_ai_on` | en | People in your contacts and chats you have replied to go to the knowledge base and the inbox (sorted like Lark), and the assistant can search and summarize them; verification codes are masked. Turning it off stops at once; to delete what the hub kept, turn it off first. | People in your contacts and chats you have replied to go to the knowledge base and the inbox (sorted like Lark), and the assistant can search and summarize them; verification codes are masked. Turning it off stops at once; to delete what the Persona server kept, turn it off first. |
|  | zh-Hans | 通讯录联系人和你回复过的会话将同步至知识库和收件箱（与飞书采用相同的分拣规则），助手可进行检索与总结，验证码会自动脱敏。关闭后立即停止同步；如需删除 hub 上已保存的数据，请先关闭此开关。 | 通讯录联系人和你回复过的会话将同步至知识库和收件箱（与飞书采用相同的分拣规则），助手可进行检索与总结，验证码会自动脱敏。关闭后立即停止同步；如需删除 Persona 服务器上已保存的数据，请先关闭此开关。 |
|  | ja | 連絡先にいる人と返信したことのある会話はナレッジと受信トレイに入り（Larkと同じく仕分け）、アシスタントが検索・要約できます。認証コードは伏せられます。オフにするとすぐ止まります。ハブに保存済みのものを削除するには、先にオフにしてください。 | 連絡先にいる人と返信したことのある会話はナレッジと受信トレイに入り（Larkと同じく仕分け）、アシスタントが検索・要約できます。認証コードは伏せられます。オフにするとすぐ止まります。Persona サーバーに保存済みのものを削除するには、先にオフにしてください。 |
| `lib-connectors.logout` | en | The credentials and sign-in saved on the hub will be deleted, and you'll need to sign in again to use it. Access granted in the service itself isn't revoked automatically, so revoke it there if needed. | The credentials and sign-in saved on the Persona server will be deleted, and you'll need to sign in again to use it. Access granted in the service itself isn't revoked automatically, so revoke it there if needed. |
|  | zh-Hans | hub 上保存的凭据和登录状态将被删除，下次使用需重新登录。你在该服务中授予的访问权限不会自动撤销，如有需要请前往对应服务手动取消。 | Persona 服务器上保存的凭据和登录状态将被删除，下次使用需重新登录。你在该服务中授予的访问权限不会自动撤销，如有需要请前往对应服务手动取消。 |
|  | ja | ハブに保存した認証情報とログイン状態は削除され、再び使うにはもう一度ログインが必要です。サービス側の認可は自動では取り消されないため、必要に応じてそちらで取り消してください。 | Persona サーバーに保存した認証情報とログイン状態は削除され、再び使うにはもう一度ログインが必要です。サービス側の認可は自動では取り消されないため、必要に応じてそちらで取り消してください。 |
| `lib-connectors.logout_remote` | en | The API credentials and sign-in saved on the hub will be deleted, and this device's session on {name} will end too. You'll need to sign in again to use it. | The API credentials and sign-in saved on the Persona server will be deleted, and this device's session on {name} will end too. You'll need to sign in again to use it. |
|  | zh-Hans | hub 上保存的 API 凭据和登录状态将被删除，同时会终止该设备在 {name} 中的会话。下次使用需重新登录。 | Persona 服务器上保存的 API 凭据和登录状态将被删除，同时会终止该设备在 {name} 中的会话。下次使用需重新登录。 |
|  | ja | ハブに保存したAPI認証情報とログイン状態は削除され、{name}側のこのデバイスのセッションも終了します。再び使うにはもう一度ログインしてください。 | Persona サーバーに保存したAPI認証情報とログイン状態は削除され、{name}側のこのデバイスのセッションも終了します。再び使うにはもう一度ログインしてください。 |
| `lib-connectors.sign_in_footer` | en | The sign-in is stored encrypted on the hub and deleted when you sign out. | The sign-in is stored encrypted on the Persona server and deleted when you sign out. |
|  | zh-Hans | 登录状态会加密保存在 hub 上，退出登录时将自动删除。 | 登录状态会加密保存在 Persona 服务器上，退出登录时将自动删除。 |
|  | ja | ログイン状態はハブに暗号化して保存され、ログアウトすると削除されます。 | ログイン状態は Persona サーバーに暗号化して保存され、ログアウトすると削除されます。 |
| `lib-connectors.telegram_sign_in_footer` | en | API credentials and the sign-in are stored encrypted on the hub, and only api_id is shown. Both are deleted when you sign out. | API credentials and the sign-in are stored encrypted on the Persona server, and only api_id is shown. Both are deleted when you sign out. |
|  | zh-Hans | API 凭据与登录状态会加密保存在 hub 上，界面仅显示 api_id。退出登录时，两者将一并删除。 | API 凭据与登录状态会加密保存在 Persona 服务器上，界面仅显示 api_id。退出登录时，两者将一并删除。 |
|  | ja | API認証情報とログイン状態はハブに暗号化して保存され、表示されるのはapi_idだけです。ログアウトすると両方削除されます。 | API認証情報とログイン状態は Persona サーバーに暗号化して保存され、表示されるのはapi_idだけです。ログアウトすると両方削除されます。 |
| `lib-extension-market.builtin` | en | Built into the hub | Built into the Persona server |
|  | zh-Hans | hub 内置 | Persona 服务器内置 |
|  | ja | ハブに内蔵 | Persona サーバーに内蔵 |
| `lib-extension-market.spec_hint` | en | Three ways to write it: an https address (for a directory on a site, its persona-extensions.json is read; or the index file itself); github:owner/repo[@branch] (read through the GitHub API; add a token for a private repository); git:<address>[#branch] (git@host:path.git, ssh://…, https://…; the git: prefix is optional for git@ addresses; uses the hub machine's own SSH credentials, no token). The address goes to the hub as is, and the hub says why if it can't be read. | Three ways to write it: an https address (for a directory on a site, its persona-extensions.json is read; or the index file itself); github:owner/repo[@branch] (read through the GitHub API; add a token for a private repository); git:<address>[#branch] (git@host:path.git, ssh://…, https://…; the git: prefix is optional for git@ addresses; uses the SSH credentials of the computer running the Persona server, no token). The address goes to the Persona server as is; if it can't read the address, it says why. |
|  | zh-Hans | 支持三种地址格式：https 地址（若指向网站目录则自动读取其中的 persona-extensions.json，也可直接填写索引文件地址）；github:owner/repo[@分支]（通过 GitHub API 读取，私有仓库请填写 token）；git:<地址>[#分支]（支持 git@host:path.git、ssh://…、https://…，其中 git@ 地址可省略 git: 前缀，默认使用 hub 所在机器的 SSH 凭据，无需 token）。地址将原样提交给 hub，若无法读取，hub 会返回具体原因。 | 支持三种地址格式：https 地址（若指向网站目录则自动读取其中的 persona-extensions.json，也可直接填写索引文件地址）；github:owner/repo[@分支]（通过 GitHub API 读取，私有仓库请填写 token）；git:<地址>[#分支]（支持 git@host:path.git、ssh://…、https://…，其中 git@ 地址可省略 git: 前缀，默认使用运行 Persona 服务器的电脑上的 SSH 凭据，无需 token）。地址将原样提交给 Persona 服务器，若无法读取，会返回具体原因。 |
|  | ja | 書き方は3通りです：httpsアドレス（サイト上のディレクトリならその中のpersona-extensions.json、またはインデックスファイルそのもの）、github:owner/repo[@ブランチ]（GitHub API経由で読み込み。プライベートリポジトリはtokenを入力）、git:<アドレス>[#ブランチ]（git@host:path.git、ssh://…、https://…。git@の場合は先頭のgit:を省略できます。ハブのマシン自身のSSH認証情報を使うため、tokenは不要です）。アドレスはそのままハブに渡され、読み込めないときはハブが理由を表示します。 | 書き方は3通りです：httpsアドレス（サイト上のディレクトリならその中のpersona-extensions.json、またはインデックスファイルそのもの）、github:owner/repo[@ブランチ]（GitHub API経由で読み込み。プライベートリポジトリはtokenを入力）、git:<アドレス>[#ブランチ]（git@host:path.git、ssh://…、https://…。git@の場合は先頭のgit:を省略できます。Persona サーバーを動かしているコンピューター自身のSSH認証情報を使うため、tokenは不要です）。アドレスはそのまま Persona サーバーに渡され、読み込めないときはその理由が表示されます。 |
| `lib-extensions.program_lease_expired` | en | Disconnected from the hub too long, so the program stopped; it starts again once connected | Disconnected from the Persona server too long, so the program stopped; it starts again once connected |
|  | zh-Hans | 与 hub 断开连接时间过长，程序已停止；重新连接后将自动启动 | 与 Persona 服务器断开连接时间过长，程序已停止；重新连接后将自动启动 |
|  | ja | ハブとの切断が長すぎたためプログラムを停止しました。接続後に再起動します | Persona サーバーとの切断が長すぎたためプログラムを停止しました。接続後に再起動します |
| `lib-extensions.program_waiting` | en | Waiting for the hub to send the program | Waiting for the Persona server to send the program |
|  | zh-Hans | 等待 hub 下发程序 | 等待 Persona 服务器下发程序 |
|  | ja | ハブがプログラムを送るのを待っています | Persona サーバーがプログラムを送るのを待っています |
| `lib-extensions.state_incompatible` | en | Not supported on this hub | Not supported on this Persona server |
|  | zh-Hans | 此 hub 不支持 | 此 Persona 服务器不支持 |
|  | ja | このハブでは使えません | この Persona サーバーでは使えません |
| `lib-extensions.upgrade_incompatible` | en | This hub can't install it | This Persona server can't install it |
|  | zh-Hans | 此 hub 无法安装 | 此 Persona 服务器无法安装 |
|  | ja | このハブにはインストールできません | この Persona サーバーにはインストールできません |
| `lib-extensions.upgrade_incompatible_detail` | en | This hub can't install it: {detail} | This Persona server can't install it: {detail} |
|  | zh-Hans | 此 hub 无法安装：{detail} | 此 Persona 服务器无法安装：{detail} |
|  | ja | このハブにはインストールできません：{detail} | この Persona サーバーにはインストールできません：{detail} |
| `lib-file-ops.hub_outdated` | en | The hub is too old to change files. Update it and try again | The Persona server is too old to change files. Update it and try again |
|  | zh-Hans | hub 版本过旧，暂不支持修改文件。请更新 hub 后重试。 | Persona 服务器版本过旧，暂不支持修改文件。请更新 Persona 服务器后重试。 |
|  | ja | hub が古く、ファイルの変更に対応していません。hub を更新してからもう一度お試しください | Persona サーバーが古く、ファイルの変更に対応していません。Persona サーバーを更新してからもう一度お試しください |
| `lib-hub-update.cannot_update` | en | This hub doesn't update itself. | This Persona server doesn't update itself. |
|  | zh-Hans | 此 hub 不支持自动更新。 | 此 Persona 服务器不支持自动更新。 |
|  | ja | このハブは自動で更新されません。 | この Persona サーバーは自動で更新されません。 |
| `lib-hub-update.cannot_update_why` | en | This hub doesn't update itself: {why}. | This Persona server doesn't update itself: {why}. |
|  | zh-Hans | 此 hub 不支持自动更新：{why}。 | 此 Persona 服务器不支持自动更新：{why}。 |
|  | ja | このハブは自動で更新されません：{why}。 | この Persona サーバーは自動で更新されません：{why}。 |
| `lib-hub-update.docker_how` | en | A Docker hub updates with a new image. When there is one, run this in the compose file's folder: | A Persona server running in Docker updates with a new image. When there is one, run this in the compose file's folder: |
|  | zh-Hans | Docker 部署的 hub 通过拉取新镜像更新。有新镜像时，请在 compose 文件所在目录下运行： | Docker 部署的 Persona 服务器通过拉取新镜像更新。有新镜像时，请在 compose 文件所在目录下运行： |
|  | ja | Dockerで動くハブは新しいイメージで更新します。新しいイメージがあれば、composeファイルのあるディレクトリで実行します： | Dockerで動く Persona サーバーは新しいイメージで更新します。新しいイメージがあれば、composeファイルのあるディレクトリで実行します： |
| `lib-hub-update.docker_run` | en | On the hub machine, run in the compose file's folder: | On the computer running the Persona server, run in the compose file's folder: |
|  | zh-Hans | 在 hub 所在机器的 compose 文件所在目录下运行： | 在运行 Persona 服务器的电脑上，进入 compose 文件所在目录运行： |
|  | ja | ハブのマシンで、composeファイルのあるディレクトリで実行します： | Persona サーバーを動かしているコンピューターで、composeファイルのあるディレクトリで実行します： |
| `lib-hub-update.docker_set_image` | en | On the hub machine, set PERSONA_IMAGE in the .env next to the compose file to: | On the computer running the Persona server, set PERSONA_IMAGE in the .env next to the compose file to: |
|  | zh-Hans | 在 hub 所在机器上，将 compose 文件同级目录中 .env 的 PERSONA_IMAGE 修改为： | 在运行 Persona 服务器的电脑上，将 compose 文件同级目录中 .env 的 PERSONA_IMAGE 修改为： |
|  | ja | ハブのマシンで、composeファイルと同じ場所にある.envのPERSONA_IMAGEを次に変更します： | Persona サーバーを動かしているコンピューターで、composeファイルと同じ場所にある.envのPERSONA_IMAGEを次に変更します： |
| `lib-hub-update.notice_auto_on` | en | The hub updates itself when idle | The Persona server updates itself when idle |
|  | zh-Hans | hub 会在空闲时自动更新 | Persona 服务器会在空闲时自动更新 |
|  | ja | ハブはアイドル時に自動で更新されます | Persona サーバーはアイドル時に自動で更新されます |
| `lib-hub-update.notice_available` | en | Hub version {version} is available | Persona server version {version} is available |
|  | zh-Hans | hub 有新版本 {version} | Persona 服务器有新版本 {version} |
|  | ja | ハブの新しいバージョン {version} があります | Persona サーバーの新しいバージョン {version} があります |
| `lib-hub-update.notice_new_image` | en | A new hub image {version} is available | A new Persona server image {version} is available |
|  | zh-Hans | hub 有新镜像 {version} | Persona 服务器有新镜像 {version} |
|  | ja | ハブの新しいイメージ {version} があります | Persona サーバーの新しいイメージ {version} があります |
| `lib-hub-update.notice_open` | en | Open Settings › Hub | Open Settings › Persona server |
|  | zh-Hans | 打开设置 › hub | 打开设置 › Persona 服务器 |
|  | ja | 設定 › ハブを開く | 設定 › Persona サーバーを開く |
| `lib-hub-update.notice_updating` | en | Hub updating: {what} | Persona server updating: {what} |
|  | zh-Hans | hub 正在更新：{what} | Persona 服务器正在更新：{what} |
|  | ja | ハブを更新中：{what} | Persona サーバーを更新中：{what} |
| `lib-hub-update.warning_source_behind` | en | The update source {url} ({from}) has nothing newer than {version}, which is older than this hub, so it looks stopped. Set update.url in hub.json to another source. | The update source {url} ({from}) has nothing newer than {version}, which is older than this Persona server, so it looks stopped. Set update.url in hub.json to another source. |
|  | zh-Hans | 更新源 {url}（{from}）的最新版本仅为 {version}，低于当前 hub 版本，可能已停止更新。请在 hub.json 中修改 update.url 以更换更新源。 | 更新源 {url}（{from}）的最新版本仅为 {version}，低于当前 Persona 服务器版本，可能已停止更新。请在 hub.json 中修改 update.url 以更换更新源。 |
|  | ja | 更新元 {url}（{from}）の最新は {version} で、このハブより古いため、更新が止まっているようです。hub.json の update.url で別の更新元を指定してください。 | 更新元 {url}（{from}）の最新は {version} で、この Persona サーバーより古いため、更新が止まっているようです。hub.json の update.url で別の更新元を指定してください。 |
| `lib-hubs.already_added` | en | This hub is already in the list | This server is already in the list |
|  | zh-Hans | 该 hub 已在列表中 | 该服务器已在列表中 |
|  | ja | このハブはすでに一覧にあります | このサーバーはすでに一覧にあります |
| `lib-hubs.too_many_one` | en | You can save up to {count} hub | You can save up to {count} server |
| `lib-hubs.too_many_other` | en | You can save up to {count} hubs | You can save up to {count} servers |
|  | zh-Hans | 最多可保存 {count} 台 hub | 最多可保存 {count} 台服务器 |
|  | ja | 保存できるハブは最大{count}台です | 保存できるサーバーは最大{count}台です |
| `lib-hubs.url_empty` | en | Enter the hub's address | Enter the Persona server's address |
|  | zh-Hans | 请输入 hub 地址 | 请输入 Persona 服务器地址 |
|  | ja | ハブのアドレスを入力してください | Persona サーバーのアドレスを入力してください |
| `lib-hubs.url_path` | en | Enter only the hub's address (a reverse proxy's sub-path is fine), without ? or # | Enter only the Persona server's address (a reverse proxy's sub-path is fine), without ? or # |
|  | zh-Hans | 请仅填写 hub 地址（支持反向代理子路径），不要包含 ? 或 # 及其后的内容 | 请仅填写 Persona 服务器地址（支持反向代理子路径），不要包含 ? 或 # 及其后的内容 |
|  | ja | ハブのアドレスだけを入力してください（リバースプロキシのサブパスは可）。? や # 以降は含めないでください | Persona サーバーのアドレスだけを入力してください（リバースプロキシのサブパスは可）。? や # 以降は含めないでください |
| `lib-lark-display.not_logged_in` | en | The hub's Lark gateway is not signed in to Lark. Sign in again on the hub's machine. | The Persona server's Lark gateway is not signed in to Lark. Sign in again on the computer running the Persona server. |
|  | zh-Hans | hub 连接的飞书网关尚未登录飞书，请前往 hub 所在机器重新登录。 | Persona 服务器连接的飞书网关尚未登录飞书，请前往运行 Persona 服务器的电脑重新登录。 |
|  | ja | ハブに接続されたLarkゲートウェイがLarkにログインしていません。ハブのマシンでもう一度ログインしてください。 | Persona サーバーに接続されたLarkゲートウェイがLarkにログインしていません。Persona サーバーを動かしているコンピューターでもう一度ログインしてください。 |
| `lib-lark-display.upgrade_read` | en | Update the hub and the Lark gateway to use message display settings. | Update the Persona server and the Lark gateway to use message display settings. |
|  | zh-Hans | 请先更新 hub 和飞书网关，以使用消息显示设置。 | 请先更新 Persona 服务器和飞书网关，以使用消息显示设置。 |
|  | ja | メッセージ表示の設定を使うには、ハブとLarkゲートウェイを更新してください。 | メッセージ表示の設定を使うには、Persona サーバーとLarkゲートウェイを更新してください。 |
| `lib-lark-pins.hub_upgrade` | en | Update the hub to use pinned messages: open Hub in Settings and check for updates. | Update the Persona server to use pinned messages: open Persona server in Settings and check for updates. |
|  | zh-Hans | 请先更新 hub 以使用 Pin 消息：前往「设置 › hub」检查更新。 | 请先更新 Persona 服务器以使用 Pin 消息：前往「设置 › Persona 服务器」检查更新。 |
|  | ja | ピン留めメッセージを使うにはハブを更新してください。設定でハブを開き、アップデートを確認してください。 | ピン留めメッセージを使うには Persona サーバーを更新してください。設定で Persona サーバーを開き、アップデートを確認してください。 |
| `lib-lark-pins.not_logged_in` | en | The hub's Lark gateway isn't signed in to Lark | The Persona server's Lark gateway isn't signed in to Lark |
|  | zh-Hans | hub 连接的飞书网关尚未登录飞书 | Persona 服务器连接的飞书网关尚未登录飞书 |
|  | ja | ハブに接続されたLark ゲートウェイがLarkにログインしていません | Persona サーバーに接続されたLark ゲートウェイがLarkにログインしていません |
| `lib-launcher-list.timeout` | en | The hub didn't answer within {seconds} seconds | The Persona server didn't answer within {seconds} seconds |
|  | zh-Hans | hub 在 {seconds} 秒内未响应 | Persona 服务器在 {seconds} 秒内未响应 |
|  | ja | ハブが {seconds} 秒以内に応答しませんでした | Persona サーバーが {seconds} 秒以内に応答しませんでした |
| `lib-machine-capabilities.tools_hub_outdated` | en | Update the hub to see | Update the Persona server to see |
|  | zh-Hans | 更新 hub 后即可查看 | 更新 Persona 服务器后即可查看 |
|  | ja | hub を更新すると表示されます | Persona サーバーを更新すると表示されます |
| `lib-machine-deploy.confirming_message` | en | Waiting for the node to reconnect and match the hub's version… | Waiting for Persona on this computer to reconnect and match the Persona server's version… |
|  | zh-Hans | 正在等待 node 重新连接，并确认其与 hub 版本一致… | 正在等待这台电脑上的 Persona 重新连接，并确认其与 Persona 服务器版本一致… |
|  | ja | ノードの再接続と、ハブとのバージョン一致を確認しています… | このコンピューターの Persona の再接続と、Persona サーバーとのバージョン一致を確認しています… |
| `lib-machine-deploy.deploying_message` | en | Updating the node; then it must match the hub's version… | Updating Persona on this computer; then it must match the Persona server's version… |
|  | zh-Hans | 正在更新 node，完成后将确认其与 hub 版本一致… | 正在更新这台电脑上的 Persona，完成后将确认其与 Persona 服务器版本一致… |
|  | ja | ノードを更新しています。完了後、ハブとのバージョン一致を確認します… | このコンピューターの Persona を更新しています。完了後、Persona サーバーとのバージョン一致を確認します… |
| `lib-machine-deploy.transferring_message` | en | Sending the hub's node version to this computer… | Sending this computer the same version of Persona as the Persona server… |
|  | zh-Hans | 正在将 hub 对应版本的 node 传输到这台电脑… | 正在将与 Persona 服务器版本一致的 Persona 传输到这台电脑… |
|  | ja | ハブと同じバージョンのノードをこのコンピューターに転送しています… | Persona サーバーと同じバージョンの Persona をこのコンピューターに転送しています… |
| `lib-machine-detail.conn_link` | en | This computer connects to the hub (computer link) | This computer connects to the Persona server (computer link) |
|  | zh-Hans | 由这台电脑主动连接 hub（电脑链路） | 由这台电脑主动连接 Persona 服务器（电脑链路） |
|  | ja | このコンピューターからハブに接続（コンピューターリンク） | このコンピューターから Persona サーバーに接続（コンピューターリンク） |
| `lib-machine-detail.conn_local` | en | The hub machine, running the node directly | The computer running the Persona server (Persona runs here directly) |
|  | zh-Hans | hub 所在的机器，直接运行 node | 运行 Persona 服务器的电脑，Persona 直接在这台电脑上运行 |
|  | ja | ハブのマシン（ノードを直接実行） | Persona サーバーを動かしているコンピューター（このコンピューターの Persona を直接実行） |
| `lib-machine-detail.conn_ssh` | en | Hub connects via ssh {host} | The Persona server connects via ssh {host} |
|  | zh-Hans | hub 通过 ssh {host} 连接 | Persona 服务器通过 ssh {host} 连接 |
|  | ja | ハブがssh {host}で接続 | Persona サーバーがssh {host}で接続 |
| `lib-machine-diagnosis.hub_outdated` | en | The hub is too old to say what is using this computer. Update the hub to see it. | The Persona server is too old to say what is using this computer. Update the Persona server to see it. |
|  | zh-Hans | hub 版本过旧，无法查看这台电脑的资源占用情况。请更新 hub 后再试。 | Persona 服务器版本过旧，无法查看这台电脑的资源占用情况。请更新 Persona 服务器后再试。 |
|  | ja | hub が古いため、このコンピュータで何がリソースを使っているか確認できません。hub を更新してください。 | Persona サーバーが古いため、このコンピューターで何がリソースを使っているか確認できません。Persona サーバーを更新してください。 |
| `lib-mesh.via_peer` | en | Via linked hub | Via a linked Persona server |
|  | zh-Hans | 经互联 hub | 经互联的 Persona 服务器 |
|  | ja | ハブ連携経由 | 連携先の Persona サーバー経由 |
| `lib-new-agent.outcome_unknown` | en | The hub doesn't know how this request ended | The Persona server doesn't know how this request ended |
|  | zh-Hans | hub 无法确认此请求的处理结果 | Persona 服务器无法确认此请求的处理结果 |
|  | ja | このリクエストの結果をハブも把握していません | このリクエストの結果を Persona サーバーも把握していません |
| `lib-outbox.delivery_not_recorded` | en | The hub has no record of this send. You can retry. | The Persona server has no record of this send. You can retry. |
|  | zh-Hans | 中枢未查到这次发送，可以重发。 | Persona 服务器未查到这次发送，可以重发。 |
|  | ja | ハブにこの送信の記録がありません。再送信できます。 | Persona サーバーにこの送信の記録がありません。再送信できます。 |
| `lib-provider-scope.summary_none` | en | Hub only | Persona server only |
|  | zh-Hans | 仅限 hub | 仅限 Persona 服务器 |
|  | ja | ハブのみ | Persona サーバーのみ |
| `lib-readiness.action_open_admin` | en | Open hub admin | Open Server admin |
| `lib-start-retry.retry_launcher_unsupported` | en | This hub can't start it on another launcher yet. Update Persona on the hub, or Retry. | This Persona server can't start it on another launcher yet. Update the Persona server, or Retry. |
|  | zh-Hans | 当前 hub 暂不支持切换启动器重试。请先更新 hub 上的 Persona，或直接重试。 | 当前 Persona 服务器暂不支持切换启动器重试。请先更新 Persona 服务器，或直接重试。 |
|  | ja | このハブはまだ別のランチャーで再試行できません。ハブの Persona を更新するか、そのまま再試行してください。 | この Persona サーバーはまだ別のランチャーで再試行できません。Persona サーバーを更新するか、そのまま再試行してください。 |
| `lib-todos.create_unconfirmed` | en | The hub hasn't confirmed this create yet. Check its result before creating another one. | The Persona server hasn't confirmed this create yet. Check its result before creating another one. |
|  | zh-Hans | hub 尚未确认创建结果，请先查看是否已创建成功，避免重复创建。 | Persona 服务器尚未确认创建结果，请先查看是否已创建成功，避免重复创建。 |
|  | ja | ハブが作成を確認していません。もう一度作成する前に結果を確認してください。 | Persona サーバーが作成を確認していません。もう一度作成する前に結果を確認してください。 |
| `lib-todos.images_cleanup_failed` | en | The hub created a to-do without its images and couldn't remove it. Your draft is still here; check the to-do list. | The Persona server created a to-do without its images and couldn't remove it. Your draft is still here; check the to-do list. |
|  | zh-Hans | hub 已创建不含图片的待办且无法自动清理。你的草稿已保留，请前往待办列表检查。 | Persona 服务器已创建不含图片的待办且无法自动清理。你的草稿已保留，请前往待办列表检查。 |
|  | ja | 画像のないToDoが作成され、削除できませんでした。下書きは残っています。ToDo一覧を確認してください。 | Persona サーバーが画像のないToDoを作成し、削除できませんでした。下書きは残っています。ToDo一覧を確認してください。 |
| `lib-todos.images_not_saved` | en | The hub didn't save the images. Your draft is still here; try again. | The Persona server didn't save the images. Your draft is still here; try again. |
|  | zh-Hans | hub 未能保存图片。你的草稿已保留，请重试。 | Persona 服务器未能保存图片。你的草稿已保留，请重试。 |
|  | ja | ハブに画像が保存されませんでした。下書きは残っています。もう一度お試しください。 | Persona サーバーに画像が保存されませんでした。下書きは残っています。もう一度お試しください。 |
| `lib-workspace-board.unsupported` | en | This hub version doesn't support the workflow board yet, or board storage isn't enabled. Update the hub. | This version of the Persona server doesn't support the workflow board yet, or board storage isn't enabled. Update the Persona server. |
|  | zh-Hans | 当前 hub 暂不支持工作流看板，可能是版本过旧或未开启看板存储。请先更新 hub。 | 当前 Persona 服务器暂不支持工作流看板，可能是版本过旧或未开启看板存储。请先更新 Persona 服务器。 |
|  | ja | このバージョンのハブはワークフローボードに未対応か、ボードの保存が有効になっていません。ハブを更新してください。 | このバージョンの Persona サーバーはワークフローボードに未対応か、ボードの保存が有効になっていません。Persona サーバーを更新してください。 |

## Everyone's entry points (sidebar, sign-in, server list)

26 keys, 78 values.

| Key | | Before | After |
|---|---|---|---|
| `app.offline_detail` | en | Can't reach the hub. Check your network and make sure the hub machine is running. | Can't reach the Persona server. Check your network and make sure the computer running the Persona server is on. |
|  | zh-Hans | 无法连接 hub，请检查网络并确认 hub 所在机器正在运行。 | 无法连接 Persona 服务器，请检查网络并确认运行 Persona 服务器的电脑已开机。 |
|  | ja | ハブに接続できません。ネットワークとハブマシンの起動状態を確認してください。 | Persona サーバーに接続できません。ネットワークと、Persona サーバーを動かしているコンピューターの起動状態を確認してください。 |
| `app.reconnecting` | en | Can't reach the hub. Retrying… | Can't reach the Persona server. Retrying… |
|  | zh-Hans | 无法连接 hub，正在重试… | 无法连接 Persona 服务器，正在重试… |
|  | ja | ハブに接続できません。再試行中… | Persona サーバーに接続できません。再試行中… |
| `disconnect.failed_body` | en | The hub didn't revoke this browser's token. Signing out anyway leaves it valid until revoked in Settings › Advanced › Devices. | The Persona server didn't revoke this browser's token. Signing out anyway leaves it valid until revoked in Settings › Advanced › Devices. |
|  | zh-Hans | hub 未能撤销此浏览器 token。强行退出后该 token 仍有效，需在「设置 › 高级 › 设备」中手动撤销。 | Persona 服务器未能撤销此浏览器 token。强行退出后该 token 仍有效，需在「设置 › 高级 › 设备」中手动撤销。 |
|  | ja | トークンを取り消せませんでした。このままサインアウトすると、「設定 › 詳細 › デバイス」で取り消すまで有効なままになります。 | Persona サーバーがこのブラウザのトークンを取り消せませんでした。このままサインアウトすると、「設定 › 詳細 › デバイス」で取り消すまで有効なままになります。 |
| `hubs.add_hub` | en | Add hub | Add server |
|  | zh-Hans | 添加 hub | 添加服务器 |
|  | ja | ハブを追加 | サーバーを追加 |
| `hubs.address_hint` | en | The address you open that hub's web page at, without a path. Without http://, https:// is used. | The address you open that Persona server's web page at, without a path. Without http://, https:// is used. |
|  | zh-Hans | 填写在浏览器中访问该 hub 网页的地址，无需包含路径。未填写 http:// 时默认使用 https://。 | 填写在浏览器中访问该 Persona 服务器网页的地址，无需包含路径。未填写 http:// 时默认使用 https://。 |
|  | ja | そのハブのWebページをブラウザーで開くときのアドレスです（パスなし）。http://を省略するとhttps://になります。 | その Persona サーバーのWebページをブラウザーで開くときのアドレスです（パスなし）。http://を省略するとhttps://になります。 |
| `hubs.address_placeholder` | en | https://<hub address> | https://<Persona server address> |
|  | zh-Hans | https://<hub 地址> | https://<Persona 服务器地址> |
|  | ja | https://<ハブのアドレス> | https://<Persona サーバーのアドレス> |
| `hubs.group_footer` | en | Switch between these hubs' web pages. Each hub keeps its own sign-in in this browser; the first time you open one, paste its token. The list is stored only in this browser, without tokens. | Switch between these Persona servers' web pages. Each server keeps its own sign-in in this browser; the first time you open one, paste its token. The list is stored only in this browser, without tokens. |
|  | zh-Hans | 在已保存的多台 hub 网页间快速切换。每台 hub 在此浏览器中独立保存登录状态，首次打开某台 hub 时需粘贴其 token。此列表仅保存在当前浏览器本地，不包含 token。 | 在已保存的多台 Persona 服务器网页间快速切换。每台服务器在此浏览器中独立保存登录状态，首次打开某台服务器时需粘贴其 token。此列表仅保存在当前浏览器本地，不包含 token。 |
|  | ja | これらのハブのWebページを切り替えます。各ハブにはこのブラウザーでそれぞれサインインし、初めて開くときはそのハブのトークンを貼り付けます。一覧はこのブラウザーにだけ保存され、トークンは含まれません。 | これらの Persona サーバーのWebページを切り替えます。各サーバーにはこのブラウザーでそれぞれサインインし、初めて開くときはそのサーバーのトークンを貼り付けます。一覧はこのブラウザーにだけ保存され、トークンは含まれません。 |
| `hubs.group_title` | en | Hubs | Persona servers |
|  | zh-Hans | hub | Persona 服务器 |
|  | ja | ハブ | Persona サーバー |
| `hubs.name_placeholder` | en | Leave empty to use the hub's own name | Leave empty to use the server's own name |
|  | zh-Hans | 留空则使用 hub 自身的名称 | 留空则使用服务器自身的名称 |
|  | ja | 空欄の場合はハブ自身の名前を使用 | 空欄の場合はサーバー自身の名前を使用 |
| `hubs.other_hubs` | en | Other hubs | Other servers |
|  | zh-Hans | 其他 hub | 其他服务器 |
|  | ja | ほかのハブ | ほかのサーバー |
| `hubs.rename_hint` | en | Changes the name in this browser only. Clear it to use the hub's own name. | Changes the name in this browser only. Clear it to use the server's own name. |
|  | zh-Hans | 仅修改此浏览器中的显示名称，清空后将恢复使用 hub 自身的名称。 | 仅修改此浏览器中的显示名称，清空后将恢复使用服务器自身的名称。 |
|  | ja | このブラウザーでの表示名だけを変更します。空にするとハブ自身の名前に戻ります。 | このブラウザーでの表示名だけを変更します。空にするとサーバー自身の名前に戻ります。 |
| `hubs.this_hub` | en | This hub | This server |
|  | zh-Hans | 这台 hub | 这台服务器 |
|  | ja | このハブ | このサーバー |
| `login.advanced` | en | Advanced: sign in with the hub's master key | Advanced: sign in with the Persona server's master key |
|  | zh-Hans | 高级：使用 hub 的主密钥登录 | 高级：使用 Persona 服务器的主密钥登录 |
|  | ja | 詳細：ハブのマスターキーでログイン | 詳細：Persona サーバーのマスターキーでログイン |
| `login.help_intro` | en | On a device already signed in to this hub — the service that runs on an always-on computer — create a one-time sign-in link for this browser. | On a device already signed in to this Persona server — the service that runs on an always-on computer — create a one-time sign-in link for this browser. |
|  | zh-Hans | 在一台已登录这个 hub（运行在常开电脑上的服务）的设备上，为这个浏览器生成一个一次性登录链接。 | 在一台已登录这个 Persona 服务器（运行在常开电脑上的服务）的设备上，为这个浏览器生成一个一次性登录链接。 |
|  | ja | このハブ（常時起動のコンピューターで動くサービス）にログイン済みのデバイスで、このブラウザ用のワンタイムログインリンクを作ります。 | この Persona サーバー（常時起動のコンピューターで動くサービス）にログイン済みのデバイスで、このブラウザ用のワンタイムログインリンクを作ります。 |
| `login.master_how` | en | The master key is the full-access key created when the hub was set up. Most people don't need it: use a one-time sign-in link from a signed-in device instead. The Help panel lists the exact path on web, iPhone or iPad, and Android. | The master key is the full-access key created when the Persona server was set up. Most people don't need it: use a one-time sign-in link from a signed-in device instead. The Help panel lists the exact path on web, iPhone or iPad, and Android. |
|  | zh-Hans | 主密钥是安装 hub 时创建的、拥有全部权限的密钥，大多数人用不到它。请改用已登录设备生成的一次性登录链接；「帮助」面板列出了网页、iPhone 或 iPad、Android 上的具体路径。 | 主密钥是安装 Persona 服务器时创建的、拥有全部权限的密钥，大多数人用不到它。请改用已登录设备生成的一次性登录链接；「帮助」面板列出了网页、iPhone 或 iPad、Android 上的具体路径。 |
|  | ja | マスターキーはハブのセットアップ時に作られる全権限の鍵で、ほとんどの方には必要ありません。ログイン済みデバイスのワンタイムログインリンクを使ってください。「ヘルプ」パネルに Web、iPhone / iPad、Android の手順を載せています。 | マスターキーは Persona サーバーのセットアップ時に作られる全権限の鍵で、ほとんどの方には必要ありません。ログイン済みデバイスのワンタイムログインリンクを使ってください。「ヘルプ」パネルに Web、iPhone / iPad、Android の手順を載せています。 |
| `login.master_placeholder` | en | The hub's master key (token) | The Persona server's master key (token) |
|  | zh-Hans | hub 的主密钥（token） | Persona 服务器的主密钥（token） |
|  | ja | ハブのマスターキー（トークン） | Persona サーバーのマスターキー（トークン） |
| `login.master_warning` | en | This is the hub's master key. Whoever has it can do anything, so don't share it. This browser trades it for its own credentials and doesn't keep it. | This is the Persona server's master key. Whoever has it can do anything, so don't share it. This browser trades it for its own credentials and doesn't keep it. |
|  | zh-Hans | 这是 hub 的主密钥，持有它即可执行所有操作，请勿分享给他人。登录后，此浏览器会将其换取为专属凭据，不会在本地保留主密钥。 | 这是 Persona 服务器的主密钥，持有它即可执行所有操作，请勿分享给他人。登录后，此浏览器会将其换取为专属凭据，不会在本地保留主密钥。 |
|  | ja | これはハブのマスターキーです。持っている人は何でもできるため、他人に渡さないでください。ログイン後、このブラウザーは専用の認証情報に切り替え、キーは保存しません。 | これは Persona サーバーのマスターキーです。持っている人は何でもできるため、他人に渡さないでください。ログイン後、このブラウザーは専用の認証情報に切り替え、キーは保存しません。 |
| `login.no_hub` | en | Don't have a hub yet? | Don't have a Persona server yet? |
|  | zh-Hans | 还没有 hub？ | 还没有 Persona 服务器？ |
|  | ja | ハブがまだない場合 | Persona サーバーがまだない場合 |
| `login.no_hub_what` | en | The hub is the service running on an always-on computer (a home computer, NAS or server). Your phone and the web both connect to it. This page is served by a hub. | The Persona server is the service running on an always-on computer (a home computer, NAS or server). Your phone and the web both connect to it. This page is served by a Persona server. |
|  | zh-Hans | hub 是运行在一台常开电脑（家里的电脑、NAS 或服务器）上的服务，手机和网页都连接到它。你当前打开的网页正是由一台 hub 提供的。 | Persona 服务器是运行在一台常开电脑（家里的电脑、NAS 或服务器）上的服务，手机和网页都连接到它。你当前打开的网页正是由一台 Persona 服务器提供的。 |
|  | ja | ハブは、常時起動のコンピューター（自宅のコンピューター、NAS、サーバー）で動くサービスです。スマートフォンも Web もここに接続します。このページもハブが配信しています。 | Persona サーバーは、常時起動のコンピューター（自宅のコンピューター、NAS、サーバー）で動くサービスです。スマートフォンも Web もここに接続します。このページも Persona サーバーが配信しています。 |
| `password.https` | en | Password sign-in requires HTTPS. Open the secure hub address | Password sign-in requires HTTPS. Open the secure Persona server address |
|  | zh-Hans | 密码登录需要 HTTPS，请通过安全的 hub 地址访问 | 密码登录需要 HTTPS，请通过安全的 Persona 服务器地址访问 |
|  | ja | パスワードログインには HTTPS が必要です。安全な hub アドレスを開いてください | パスワードログインには HTTPS が必要です。安全な Persona サーバーのアドレスを開いてください |
| `password.incompatible` | en | Incompatible hub password protocol | Incompatible Persona server password protocol |
|  | zh-Hans | hub 的密码协议不兼容 | Persona 服务器的密码协议不兼容 |
|  | ja | hub のパスワードプロトコルに互換性がありません | Persona サーバーのパスワードプロトコルに互換性がありません |
| `password.incompatible_update` | en | Incompatible hub password protocol. Update the client | Incompatible Persona server password protocol. Update the client |
|  | zh-Hans | hub 的密码协议不兼容，请更新客户端 | Persona 服务器的密码协议不兼容，请更新客户端 |
|  | ja | hub のパスワードプロトコルに互換性がありません。クライアントを更新してください | Persona サーバーのパスワードプロトコルに互換性がありません。クライアントを更新してください |
| `sidebar.agents_offline` | en | Can't reach the hub. Agents list unavailable. | Can't reach the Persona server. Agents list unavailable. |
|  | zh-Hans | 无法连接 hub，暂无法加载 Agent 列表。 | 无法连接 Persona 服务器，暂无法加载 Agent 列表。 |
|  | ja | ハブに接続できず、エージェント一覧を表示できません。 | Persona サーバーに接続できず、エージェント一覧を表示できません。 |
| `sidebar.snapshot_menu` | en | Available once the hub answers | Available once the Persona server answers |
|  | zh-Hans | 连上 hub 后才能操作 | 连上 Persona 服务器后才能操作 |
|  | ja | ハブに接続すると操作できます | Persona サーバーに接続すると操作できます |
| `sidebar.snapshot_offline` | en | Hub unreachable. Showing list from {time} | Persona server unreachable. Showing list from {time} |
|  | zh-Hans | 无法连接 hub，当前为 {time} 的缓存列表 | 无法连接 Persona 服务器，当前为 {time} 的缓存列表 |
|  | ja | ハブに接続できません。{time} 時点の一覧です | Persona サーバーに接続できません。{time} 時点の一覧です |
| `sidebar.unreachable` | en | Can't reach the hub | Can't reach the Persona server |
|  | zh-Hans | 无法连接 hub | 无法连接 Persona 服务器 |
|  | ja | ハブに接続できません | Persona サーバーに接続できません |

## Strings elsewhere that quote a renamed label or show on these pages

22 keys, 65 values.

| Key | | Before | After |
|---|---|---|---|
| `agent-sharing.need_assistant_body` | en | Ask the person who manages this hub to choose who can share this assistant's conversations, under Hub Admin › Sharing. | Ask the person who manages this Persona server to choose who can share this assistant's conversations, under Server admin › Sharing. |
|  | zh-Hans | 请让管理这个 hub 的人在 Hub Admin › 会话分享里，指定谁可以分享这个助手的对话。 | 请让管理这台 Persona 服务器的人在「服务器管理 › 会话分享」里，指定谁可以分享这个助手的对话。 |
|  | ja | このハブを管理している人に、Hub Admin › 共有 でこのアシスタントの会話を共有できる人を選んでもらってください。 | この Persona サーバーを管理している人に、「サーバー管理 › 共有」でこのアシスタントの会話を共有できる人を選んでもらってください。 |
| `agent-sharing.need_device_body` | en | This hub has more than one person, so a new device needs approval. Ask the person who manages this hub to allow it under Hub Admin › Devices. | This Persona server has more than one person, so a new device needs approval. Ask the person who manages this Persona server to allow it under Server admin › Devices. |
|  | zh-Hans | 这个 hub 有不止一个人使用，新设备需要批准。请让管理这个 hub 的人在 Hub Admin › 设备里允许它。 | 这台 Persona 服务器有不止一个人使用，新设备需要批准。请让管理这台 Persona 服务器的人在「服务器管理 › 设备」里允许它。 |
|  | ja | このハブは複数の人が使っているため、新しいデバイスには許可が必要です。このハブを管理している人に Hub Admin › デバイス で許可してもらってください。 | この Persona サーバーは複数の人が使っているため、新しいデバイスには許可が必要です。この Persona サーバーを管理している人に「サーバー管理 › デバイス」で許可してもらってください。 |
| `agent-sharing.need_ownership_body` | en | This hub has more than one person, and nobody is recorded for this conversation yet. Ask the person who manages this hub to assign it under Hub Admin › Sharing. | This Persona server has more than one person, and nobody is recorded for this conversation yet. Ask the person who manages this Persona server to assign it under Server admin › Sharing. |
|  | zh-Hans | 这个 hub 有不止一个人使用，这段对话还没有记录属于谁。请让管理这个 hub 的人在 Hub Admin › 会话分享里指定。 | 这台 Persona 服务器有不止一个人使用，这段对话还没有记录属于谁。请让管理这台 Persona 服务器的人在「服务器管理 › 会话分享」里指定。 |
|  | ja | このハブは複数の人が使っていて、この会話の持ち主がまだ記録されていません。このハブを管理している人に Hub Admin › 共有 で指定してもらってください。 | この Persona サーバーは複数の人が使っていて、この会話の持ち主がまだ記録されていません。この Persona サーバーを管理している人に「サーバー管理 › 共有」で指定してもらってください。 |
| `agent-sharing.site_config` | en | The sharing address is set in the hub's configuration file. Change it there. | The sharing address is set in the Persona server's configuration file. Change it there. |
|  | zh-Hans | 分享地址写在 hub 的配置文件里，请在那里修改。 | 分享地址写在 Persona 服务器的配置文件里，请在那里修改。 |
|  | ja | 共有アドレスはハブの設定ファイルで指定されています。そちらで変更してください。 | 共有アドレスは Persona サーバーの設定ファイルで指定されています。そちらで変更してください。 |
| `artifacts.admin_revoke_reason` | en | Forced offline by hub admin: {reason} | Forced offline by the Persona server's admin: {reason} |
|  | zh-Hans | 已被中心管理员强制下线：{reason} | 已被 Persona 服务器管理员强制下线：{reason} |
|  | ja | ハブ管理者により強制オフライン化されました：{reason} | Persona サーバーの管理者により強制オフライン化されました：{reason} |
| `artifacts.owner_enrollment_detail` | en | This device isn't approved to manage published pages on this hub yet. Ask the person who manages this hub to allow it under Hub Admin › Devices, then select Retry. On a hub with more than one owner, each new device needs this approval. | This device isn't approved to manage published pages on this Persona server yet. Ask the person who manages this Persona server to allow it under Server admin › Devices, then select Retry. On a Persona server with more than one owner, each new device needs this approval. |
|  | zh-Hans | 这台设备还没有获准管理这个 hub 上的已发布网页。请让管理这个 hub 的人在 Hub Admin › 设备里允许它，然后点「重试」。有不止一位主人的 hub，每台新设备都需要这样批准。 | 这台设备还没有获准管理这台 Persona 服务器上的已发布网页。请让管理这台 Persona 服务器的人在「服务器管理 › 设备」里允许它，然后点「重试」。有不止一位主人的 Persona 服务器，每台新设备都需要这样批准。 |
|  | ja | このデバイスは、このハブの公開ページを管理する許可をまだ受けていません。このハブを管理している人に Hub Admin › デバイス で許可してもらってから、「再試行」を選んでください。所有者が複数いるハブでは、新しいデバイスごとにこの許可が必要です。 | このデバイスは、この Persona サーバーの公開ページを管理する許可をまだ受けていません。この Persona サーバーを管理している人に「サーバー管理 › デバイス」で許可してもらってから、「再試行」を選んでください。所有者が複数いる Persona サーバーでは、新しいデバイスごとにこの許可が必要です。 |
| `artifacts.paused_banner` | en | Web publishing is currently paused by the hub admin. Public links return 404 until resumed. | Web publishing is currently paused by the Persona server's admin. Public links return 404 until resumed. |
|  | zh-Hans | 中心管理员已暂停全部网页发布，恢复前所有公开链接均返回 404。 | Persona 服务器管理员已暂停全部网页发布，恢复前所有公开链接均返回 404。 |
|  | ja | ハブ管理者によりWeb公開が一時停止されています。再開されるまで公開リンクはすべて404を返します。 | Persona サーバーの管理者によりWeb公開が一時停止されています。再開されるまで公開リンクはすべて404を返します。 |
| `assistant-readiness.help_add_how` | en | In the hub's admin page, open Computers and choose Add computer. Follow the steps to install Persona Link on that computer; it connects by itself. | In Server admin, open Computers and choose Add computer. Follow the steps to install Persona Link on that computer; it connects by itself. |
|  | zh-Hans | 在 hub 管理界面打开「电脑」，点击「添加电脑」，然后按提示在目标电脑上安装 Persona Link，安装后会自动连接。 | 在「服务器管理」中打开「电脑」，点击「添加电脑」，然后按提示在目标电脑上安装 Persona Link，安装后会自动连接。 |
|  | ja | hub の管理画面で「コンピューター」を開き、「コンピューターを追加」を選びます。案内どおりにそのコンピューターへ Persona Link を入れると、自動でつながります。 | 「サーバー管理」で「コンピューター」を開き、「コンピューターを追加」を選びます。案内どおりにそのコンピューターへ Persona Link を入れると、自動でつながります。 |
| `assistant-readiness.help_add_note` | en | The admin page has its own password, and by default it only opens from the hub's own network. If it won't open, use a computer on that network. Once the computer connects, this updates by itself. | The admin page has its own password, and by default it only opens from the Persona server's own network. If it won't open, use a computer on that network. Once the computer connects, this updates by itself. |
|  | zh-Hans | 管理界面使用独立密码登录，默认仅限在 hub 所在网络中访问；若无法打开，请改用同一网络下的电脑。电脑连接成功后，此页面会自动更新，无需手动刷新。 | 管理界面使用独立密码登录，默认仅限在 Persona 服务器所在网络中访问；若无法打开，请改用同一网络下的电脑。电脑连接成功后，此页面会自动更新，无需手动刷新。 |
|  | ja | 管理画面は専用のパスワードでログインします。既定では hub と同じネットワークからしか開けないので、開けない場合は同じネットワークのコンピューターから開いてください。コンピューターがつながると、ここは自動で更新されます。 | 管理画面は専用のパスワードでログインします。既定では Persona サーバーと同じネットワークからしか開けないので、開けない場合は同じネットワークのコンピューターから開いてください。コンピューターがつながると、ここは自動で更新されます。 |
| `assistant-readiness.open_admin_machines` | en | Open hub admin | Open Server admin |
|  | zh-Hans | 打开 hub 管理界面 | 打开服务器管理 |
| `disconnect-confirm.body` | en | Signs this browser out and revokes its access on the hub. You'll need to pair again to use Persona here. | Signs this browser out and revokes its access on the Persona server. You'll need to pair again to use Persona here. |
|  | zh-Hans | 将退出当前浏览器并收回 hub 访问权限，之后使用需重新配对。 | 将退出当前浏览器并收回 Persona 服务器访问权限，之后使用需重新配对。 |
|  | ja | このブラウザーをサインアウトし、ハブのアクセスを取り消します。再度使うには再ペアリングが必要です。 | このブラウザーをサインアウトし、Persona サーバーのアクセスを取り消します。再度使うには再ペアリングが必要です。 |
| `language.account_hint` | en | Used for assistant replies, generated instructions, server notifications, and bot replies across all devices. Doesn't change this browser's UI language. | Used for assistant replies, generated instructions, Persona server notifications, and bot replies across all devices. Doesn't change this browser's UI language. |
|  | zh-Hans | 用于所有设备上的助手回复、生成指令、服务端通知和机器人回复，不影响当前浏览器界面语言。 | 用于所有设备上的助手回复、生成指令、Persona 服务器通知和机器人回复，不影响当前浏览器界面语言。 |
|  | ja | 全端末でのアシスタント返信、生成指示、サーバー通知、ボット返信に適用されます。このブラウザの画面言語は変わりません。 | 全端末でのアシスタント返信、生成指示、Persona サーバー通知、ボット返信に適用されます。このブラウザの画面言語は変わりません。 |
| `language.account_label` | en | Assistant and hub reply language | Assistant and Persona server reply language |
|  | zh-Hans | 助手与 Hub 回复语言 | 助手与 Persona 服务器回复语言 |
|  | ja | アシスタントとハブの返信言語 | アシスタントと Persona サーバーの返信言語 |
| `language.account_load_failed` | en | Could not read the assistant and hub reply language. | Could not read the assistant and Persona server reply language. |
|  | zh-Hans | 无法读取助手与 Hub 回复语言。 | 无法读取助手与 Persona 服务器回复语言。 |
|  | ja | アシスタントとハブの返信言語を読み取れませんでした。 | アシスタントと Persona サーバーの返信言語を読み取れませんでした。 |
| `language.account_save_failed` | en | Could not change the assistant and hub reply language: {error} | Could not change the assistant and Persona server reply language: {error} |
|  | zh-Hans | 无法更改助手与 Hub 回复语言：{error} | 无法更改助手与 Persona 服务器回复语言：{error} |
|  | ja | アシスタントとハブの返信言語を変更できませんでした：{error} | アシスタントと Persona サーバーの返信言語を変更できませんでした：{error} |
| `language.account_unsupported` | en | Update this hub to change the account-wide assistant and hub reply language. | Update this Persona server to change the account-wide assistant and Persona server reply language. |
|  | zh-Hans | 请更新此 Hub，以更改账户级的助手与 Hub 回复语言。 | 请更新此 Persona 服务器，以更改账户级的助手与 Persona 服务器回复语言。 |
|  | ja | アカウント全体のアシスタントとハブの返信言語を変更するには、このハブを更新してください。 | アカウント全体のアシスタントと Persona サーバーの返信言語を変更するには、この Persona サーバーを更新してください。 |
| `pageboundary.chunk_body` | en | The hub may have updated. Reload to continue. | The Persona server may have updated. Reload to continue. |
|  | zh-Hans | hub 可能刚更新，重新加载即可恢复。 | Persona 服务器可能刚更新，重新加载即可恢复。 |
|  | ja | ハブが更新された可能性があります。再読み込みしてください。 | Persona サーバーが更新された可能性があります。再読み込みしてください。 |
| `ui-look.font_browser_hint` | en | When off, font choices are shared with other browsers connected to this hub. | When off, font choices are shared with other browsers connected to this Persona server. |
|  | zh-Hans | 关闭后，字体设置将与连接到同一 hub 的其他浏览器共享。 | 关闭后，字体设置将与连接到同一 Persona 服务器的其他浏览器共享。 |
|  | ja | オフにすると、同じハブに接続する他のブラウザーとフォント設定を共有します。 | オフにすると、同じ Persona サーバーに接続する他のブラウザーとフォント設定を共有します。 |
| `whats-new.auto_disabled` | en | Auto-popup is off. Re-enable in Settings › Hub. | Auto-popup is off. Re-enable in Settings › Persona server. |
|  | zh-Hans | 已关闭自动弹出，可在「设置 › Hub」重新开启。 | 已关闭自动弹出，可在「设置 › Persona 服务器」重新开启。 |
|  | ja | 自動表示をオフにしました。「設定 › ハブ」で戻せます。 | 自動表示をオフにしました。「設定 › Persona サーバー」で戻せます。 |
| `workspace-board.setting_hint` | en | Lays out your agents as a board by code folder, with its own entry in the sidebar. Off by default. Saved on the hub, so every browser matches. Turning it off only hides it; the board's contents stay. | Lays out your agents as a board by code folder, with its own entry in the sidebar. Off by default. Saved on the Persona server, so every browser matches. Turning it off only hides it; the board's contents stay. |
|  | zh-Hans | 按代码目录将 Agent 组织为看板，并在侧边栏中显示独立入口。此功能默认关闭，开关状态保存在 hub 上并同步至所有浏览器。关闭后仅隐藏入口，看板内容仍会保留。 | 按代码目录将 Agent 组织为看板，并在侧边栏中显示独立入口。此功能默认关闭，开关状态保存在 Persona 服务器上并同步至所有浏览器。关闭后仅隐藏入口，看板内容仍会保留。 |
|  | ja | コードのフォルダごとにエージェントをボードに並べ、サイドバーに入口を追加します。既定はオフです。ハブに保存されるため、どのブラウザーでも同じです。オフにしても非表示になるだけで、ボードの内容は残ります。 | コードのフォルダごとにエージェントをボードに並べ、サイドバーに入口を追加します。既定はオフです。Persona サーバーに保存されるため、どのブラウザーでも同じです。オフにしても非表示になるだけで、ボードの内容は残ります。 |
| `workspaceboard.open_hub_settings` | en | Open hub settings | Open Persona server settings |
|  | zh-Hans | 打开 hub 设置 | 打开 Persona 服务器设置 |
|  | ja | ハブの設定を開く | Persona サーバーの設定を開く |
| `workspaceboard.setting_unsupported` | en | This hub's version doesn't have this switch yet. Update the hub to turn the board on or off here. | This Persona server's version doesn't have this switch yet. Update the Persona server to turn the board on or off here. |
|  | zh-Hans | 当前 hub 版本暂不支持此开关。更新 hub 后，即可在此开启或关闭工作流看板。 | 当前 Persona 服务器版本暂不支持此开关。更新 Persona 服务器后，即可在此开启或关闭工作流看板。 |
|  | ja | このハブのバージョンにはまだこのスイッチがありません。ハブを更新すると、ここでボードのオン・オフを切り替えられます。 | この Persona サーバーのバージョンにはまだこのスイッチがありません。Persona サーバーを更新すると、ここでボードのオン・オフを切り替えられます。 |

