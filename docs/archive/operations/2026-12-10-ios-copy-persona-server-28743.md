# iOS copy that calls the Persona server "hub": every catalog string (2026-12-10, #28743)

A point-in-time record of the iOS change for #28743: every value it rewords in `apple/Shared/Localization/Localizable.xcstrings`, before and after, in each language it changed. The names follow the glossary in [docs/protocol/i18n.md](../../protocol/i18n.md). Catalog keys stay as they are; only values change. iOS writes titles and buttons in Title Case ("Persona Server") and sentences in sentence case ("the Persona server").

570 keys, 1711 values.

## Web string that quotes the iOS Settings entry

| Key | | Before | After |
|---|---|---|---|
| `screen-share-screenview.unauthorized_app` | en | The hub didn't accept this device's credentials. Pair again in the app under Settings › hub. | The Persona server didn't accept this device's credentials. Pair again in the app under Settings › Persona Server. |
|  | zh-Hans | hub 未接受此设备的凭据，请在 App 的「设置 › hub」中重新配对。 | Persona 服务器未接受此设备的凭据，请在 App 的「设置 › Persona 服务器」中重新配对。 |
|  | ja | ハブがこのデバイスの資格情報を受け付けませんでした。アプリの「設定 › ハブ」で再度ペアリングしてください。 | Persona サーバーがこのデバイスの資格情報を受け付けませんでした。アプリの「設定 › Persona サーバー」で再度ペアリングしてください。 |

## iOS catalog

| Catalog key | Where | | Before | After |
|---|---|---|---|---|
| `%@ is another hub, not the one this device is paired with. Check the hub's address.` | Settings › Local Proxy, connection test error (App/LocalProxies.swift:464) | en | %1$@ is another hub, not the one this device is paired with. Check the hub's address. | %1$@ is another Persona server, not the one this device is paired with. Check the Persona server's address. |
|  |  | zh-Hans | %1$@ 是另一台 hub，不是这台设备配对的那台。检查 hub 的地址。 | %1$@ 是另一台 Persona 服务器，不是这台设备配对的那台。检查 Persona 服务器的地址。 |
|  |  | ja | %1$@は別のハブで、このデバイスがペアリングしたハブではありません。ハブのアドレスを確認してください。 | %1$@は別の Persona サーバーで、このデバイスがペアリングしたサーバーではありません。Persona サーバーのアドレスを確認してください。 |
| `%@. The hub applies it in code to what comes in from here, after the AI sorts it; a mute still wins.` | Inbox source rule sheet, explanation line (Views/Inbox/InboxPolicySheet.swift:78) | en | %1$@. The hub applies it in code to what comes in from here, after the AI sorts it; a mute still wins. | %1$@. The Persona server applies it in code to what comes in from here, after the AI sorts it; a mute still wins. |
|  |  | zh-Hans | %1$@。hub 在 AI 分拣之后按这条规则处理这里进来的内容；静音仍然优先。 | %1$@。Persona 服务器在 AI 分拣之后按这条规则处理这里进来的内容；静音仍然优先。 |
|  |  | ja | %1$@。ハブは AI の仕分けのあと、ここから届くものにこのルールを適用します。ミュートが優先されます。 | %1$@。Persona サーバーは AI の仕分けのあと、ここから届くものにこのルールを適用します。ミュートが優先されます。 |
| `%lld linked hubs in this group; you see the whole group's machines. If the connected one drops, another in the group takes over. ` | Settings › Hub Connection page (list of paired hubs), group footer; mentions the group's computers (Views/Settings/HubsView.swift:231) | en:one | %1$lld linked hub in this group; you see the whole group's machines. If the connected one drops, another in the group takes over.  | %1$lld linked Persona server in this group; you see the whole group's computers. If the connected one drops, another in the group takes over.  |
|  |  | en:other | %1$lld linked hubs in this group; you see the whole group's machines. If the connected one drops, another in the group takes over.  | %1$lld linked Persona servers in this group; you see the whole group's computers. If the connected one drops, another in the group takes over.  |
|  |  | zh-Hans | 组里 %1$lld 台 hub 互联，看到的是整组的机器；连着的那台掉了会换组里别的。 | 组里 %1$lld 台 Persona 服务器互联，看到的是整组的电脑；连着的那台掉了会换组里别的。 |
|  |  | ja | グループ内の%1$lld台のハブが連携しており、グループ全体のマシンが表示されます。接続中のハブが切れると、グループ内の別のハブに切り替わります。 | グループ内の%1$lld台の Persona サーバーが連携しており、グループ全体のコンピューターが表示されます。接続中の Persona サーバーが切れると、グループ内の別のサーバーに切り替わります。 |
| `%lld settings are pinned by hub configuration and skipped. [Model-Led Bundle]` | Persona settings bundle sheet, skipped-settings note (Views/Assistant/ModelLedBundleSheet.swift:111); same wording as the web | en:one | %lld setting is pinned by hub configuration and skipped. | %lld setting is pinned by the Persona server's configuration and skipped. |
|  |  | en:other | %lld settings are pinned by hub configuration and skipped. | %lld settings are pinned by the Persona server's configuration and skipped. |
|  |  | zh-Hans | 有 %lld 项设置已被服务端配置锁定，自动跳过。 | 有 %lld 项设置已被 Persona 服务器配置锁定，自动跳过。 |
|  |  | ja | %lld 件の設定は Hub 設定で固定されているためスキップしました。 | %lld 件の設定は Persona サーバーの設定で固定されているためスキップしました。 |
| `1 to 36500 days. Empty uses the hub's retention settings. Attachments are never kept longer than their text.` | Settings › Knowledge selection, retention days field hint (Views/Settings/KnowledgeSelectionView.swift:389) | en | 1 to 36500 days. Empty uses the hub's retention settings. Attachments are never kept longer than their text. | 1 to 36500 days. Empty uses the Persona server's retention settings. Attachments are never kept longer than their text. |
|  |  | zh-Hans | 1 到 36500 天。留空则用 hub 的保留设置。附件的保留期不会超过所属文本。 | 1 到 36500 天。留空则用 Persona 服务器的保留设置。附件的保留期不会超过所属文本。 |
|  |  | ja | 1〜36500 日。空欄の場合はハブの保持設定を使います。添付ファイルがテキストより長く保持されることはありません。 | 1〜36500 日。空欄の場合は Persona サーバーの保持設定を使います。添付ファイルがテキストより長く保持されることはありません。 |
| `A Docker hub updates with a new image: when one is out, run this in the compose file's directory` | Settings › Hub Version (update page, also lists computers), Docker update instructions (Views/Settings/HubUpdateViews.swift:651) | en | A Docker hub updates with a new image: when one is out, run this in the compose file's directory | A Persona server running in Docker updates with a new image: when one is out, run this in the compose file's directory |
|  |  | zh-Hans | Docker 部署的 hub 由新镜像更新：有新镜像时在 compose 文件所在的目录里运行 | Docker 部署的 Persona 服务器由新镜像更新：有新镜像时在 compose 文件所在的目录里运行 |
|  |  | ja | Dockerで動かすハブは新しいイメージで更新します。新しいイメージが出たら、composeファイルのあるディレクトリで次を実行します | Dockerで動かす Persona サーバーは新しいイメージで更新します。新しいイメージが出たら、composeファイルのあるディレクトリで次を実行します |
| `A hub is being disconnected. Pair again when it's done.` | pairing error shown while a disconnect is still running (App/HubSignOut.swift:45) | en | A hub is being disconnected. Pair again when it's done. | A Persona server is being disconnected. Pair again when it's done. |
|  |  | zh-Hans | 正在断开 hub，完成后再重新配对。 | 正在断开 Persona 服务器，完成后再重新配对。 |
|  |  | ja | ハブを切断しています。完了してから再ペアリングしてください。 | Persona サーバーを切断しています。完了してから再ペアリングしてください。 |
| `A hub you add joins an existing group automatically when it's linked with a hub in it; otherwise it forms its own group. Everything shows in one list, labeled with the group it comes from.` | Settings › Hub Connection page, footer under Add Hub (Views/Settings/HubsView.swift:35) | en | A hub you add joins an existing group automatically when it's linked with a hub in it; otherwise it forms its own group. Everything shows in one list, labeled with the group it comes from. | A Persona server you add joins an existing group automatically when it's linked with a server in it; otherwise it forms its own group. Everything shows in one list, labeled with the group it comes from. |
|  |  | zh-Hans | 添加的 hub 和已有的 hub 互联时自动并进那一组；不互联的单独成一组，列表里合在一起显示、标明来自哪一组。 | 添加的 Persona 服务器和已有的服务器互联时自动并进那一组；不互联的单独成一组，列表里合在一起显示、标明来自哪一组。 |
|  |  | ja | 追加したハブが既存のハブと連携していれば、自動でそのグループに入ります。連携していない場合は独立したグループになります。一覧ではまとめて表示し、どのグループのものかを示します。 | 追加した Persona サーバーが既存のサーバーと連携していれば、自動でそのグループに入ります。連携していない場合は独立したグループになります。一覧ではまとめて表示し、どのグループのものかを示します。 |
| `A key here replaces the provider's key on that computer only. Leave it empty to keep what's there. Keys are stored encrypted on the hub and never sent back.` | Settings › model provider › Computers page, per-computer keys footer (Views/Settings/ProviderComputersPage.swift:169) | en | A key here replaces the provider's key on that computer only. Leave it empty to keep what's there. Keys are stored encrypted on the hub and never sent back. | A key here replaces the provider's key on that computer only. Leave it empty to keep what's there. Keys are stored encrypted on the Persona server and never sent back. |
|  |  | zh-Hans | 这里填的 Key 只在那台电脑上替换供应商的 Key，留空保持原样。Key 加密存在 hub 上，不会再发回来。 | 这里填的 Key 只在那台电脑上替换供应商的 Key，留空保持原样。Key 加密存在 Persona 服务器上，不会再发回来。 |
|  |  | ja | ここに入れたキーは、そのコンピューターでだけプロバイダーのキーの代わりに使います。空欄なら今のままです。キーはハブに暗号化して保存され、返されることはありません。 | ここに入れたキーは、そのコンピューターでだけプロバイダーのキーの代わりに使います。空欄なら今のままです。キーは Persona サーバーに暗号化して保存され、返されることはありません。 |
| `A meeting's audio, Talk included, goes through your hub to %@, and the hub deletes it once the meeting's minutes are written. The transcript and the minutes are kept as long as your retention settings say.` | Settings › meeting transcription, privacy note when a speech service is named (Recording/MeetingTranscriptionViews.swift:53) | en | A meeting's audio, Talk included, goes through your hub to %1$@, and the hub deletes it once the meeting's minutes are written. The transcript and the minutes are kept as long as your retention settings say. | A meeting's audio, Talk included, goes through your Persona server to %1$@, and the server deletes it once the meeting's minutes are written. The transcript and the minutes are kept as long as your retention settings say. |
|  |  | zh-Hans | 会议的音频（包括“说话”）会经你的 hub 发送到 %1$@，会议纪要写好后 hub 就删除它。文字稿和会议纪要按你的保留设置保存。 | 会议的音频（包括“说话”）会经你的 Persona 服务器发送到 %1$@，会议纪要写好后服务器就删除它。文字稿和会议纪要按你的保留设置保存。 |
|  |  | ja | 会議の音声は（「話す」を含め）ハブを経由して %1$@ に送られ、議事録ができるとハブが削除します。文字起こしと議事録は保存期間の設定どおりに保存されます。 | 会議の音声は（「話す」を含め）Persona サーバーを経由して %1$@ に送られ、議事録ができるとサーバーが削除します。文字起こしと議事録は保存期間の設定どおりに保存されます。 |
| `A meeting's audio, Talk included, goes through your hub to the speech service it is set up with, and the hub deletes it once the meeting's minutes are written. The transcript and the minutes are kept as long as your retention settings say.` | Settings › meeting transcription, privacy note (Recording/MeetingTranscriptionViews.swift:55) | en | A meeting's audio, Talk included, goes through your hub to the speech service it is set up with, and the hub deletes it once the meeting's minutes are written. The transcript and the minutes are kept as long as your retention settings say. | A meeting's audio, Talk included, goes through your Persona server to the speech service it is set up with, and the server deletes it once the meeting's minutes are written. The transcript and the minutes are kept as long as your retention settings say. |
|  |  | zh-Hans | 会议的音频（包括“说话”）会经你的 hub 发送到它配置的语音服务，会议纪要写好后 hub 就删除它。文字稿和会议纪要按你的保留设置保存。 | 会议的音频（包括“说话”）会经你的 Persona 服务器发送到它配置的语音服务，会议纪要写好后服务器就删除它。文字稿和会议纪要按你的保留设置保存。 |
|  |  | ja | 会議の音声は（「話す」を含め）ハブを経由して、ハブに設定された音声サービスに送られ、議事録ができるとハブが削除します。文字起こしと議事録は保存期間の設定どおりに保存されます。 | 会議の音声は（「話す」を含め）Persona サーバーを経由して、サーバーに設定された音声サービスに送られ、議事録ができるとサーバーが削除します。文字起こしと議事録は保存期間の設定どおりに保存されます。 |
| `A sharing address is set, but the hub can't open shared pages yet. Ask the person who manages this hub to update it. [Agent Sharing]` | conversation sharing sheet, sharing-address-not-ready notice (Features/AgentSharing/AgentSharingGuidance.swift:150) | en | A sharing address is set, but the hub can't open shared pages yet. Ask the person who manages this hub to update it. | A sharing address is set, but the Persona server can't open shared pages yet. Ask the person who manages this Persona server to update it. |
|  |  | zh-Hans | 已设置分享地址，但此 Hub 暂时无法打开分享页面。请联系 Hub 管理者更新。 | 已设置分享地址，但此 Persona 服务器暂时无法打开分享页面。请联系 Persona 服务器的管理者更新。 |
|  |  | ja | 共有アドレスは設定されていますが、このハブではまだ共有ページを開けません。ハブの管理者にアップデートを依頼してください。 | 共有アドレスは設定されていますが、この Persona サーバーではまだ共有ページを開けません。Persona サーバーの管理者にアップデートを依頼してください。 |
| `A SOCKS5 proxy that another app on this device provides, such as a VPN-like client that serves 127.0.0.1 instead of taking the system VPN slot. Persona's traffic to the hub, this device's credential included, goes through it unencrypted, even for an https hub: you're trusting whatever app holds that port.` | Settings › Local Proxy page footer (Views/Settings/LocalProxyView.swift:86) | en | A SOCKS5 proxy that another app on this device provides, such as a VPN-like client that serves 127.0.0.1 instead of taking the system VPN slot. Persona's traffic to the hub, this device's credential included, goes through it unencrypted, even for an https hub: you're trusting whatever app holds that port. | A SOCKS5 proxy that another app on this device provides, such as a VPN-like client that serves 127.0.0.1 instead of taking the system VPN slot. Persona's traffic to the Persona server, this device's credential included, goes through it unencrypted, even for an https server: you're trusting whatever app holds that port. |
|  |  | zh-Hans | 这台设备上另一个 App 提供的 SOCKS5 代理，比如在 127.0.0.1 上提供代理、不占用系统 VPN 的客户端。Persona 连 hub 的流量（包括这台设备的凭据）会以明文经过它，即使 hub 用的是 https：你信任的是当时占用这个端口的 App。 | 这台设备上另一个 App 提供的 SOCKS5 代理，比如在 127.0.0.1 上提供代理、不占用系统 VPN 的客户端。Persona 连 Persona 服务器的流量（包括这台设备的凭据）会以明文经过它，即使服务器用的是 https：你信任的是当时占用这个端口的 App。 |
|  |  | ja | このデバイス上の別のアプリが提供するSOCKS5プロキシです。たとえば、システムのVPN枠を使わずに127.0.0.1でプロキシを提供するVPN型のクライアントなどです。ハブがhttpsでも、Personaからハブへの通信（このデバイスの認証情報を含む）は暗号化されずにここを通ります。信頼しているのは、そのときこのポートを使っているアプリです。 | このデバイス上の別のアプリが提供するSOCKS5プロキシです。たとえば、システムのVPN枠を使わずに127.0.0.1でプロキシを提供するVPN型のクライアントなどです。Persona サーバーがhttpsでも、Personaからサーバーへの通信（このデバイスの認証情報を含む）は暗号化されずにここを通ります。信頼しているのは、そのときこのポートを使っているアプリです。 |
| `Accept All needs a hub update. You can still accept tasks one by one.` | Persona tasks action bar, Accept All toast (Views/Assistant/Tasks/AssistantActionBar.swift:1076) | en | Accept All needs a hub update. You can still accept tasks one by one. | Accept All needs a Persona server update. You can still accept tasks one by one. |
|  |  | zh-Hans | 更新 Hub 后即可全部通过。你仍可逐项验收。 | 更新 Persona 服务器后即可全部通过。你仍可逐项验收。 |
|  |  | ja | 一括承認にはハブの更新が必要です。タスクは個別に承認できます。 | 一括承認には Persona サーバーの更新が必要です。タスクは個別に承認できます。 |
| `Active credentials are file-managed on the hub. Service controls below follow this section's edit permissions. [Integrations]` | Integrations › integration detail, credentials note (Features/Integrations/IntegrationDetailView.swift:239) | en | Active credentials are file-managed on the hub. Service controls below follow this section's edit permissions. | Active credentials are file-managed on the Persona server. Service controls below follow this section's edit permissions. |
|  |  | zh-Hans | 当前凭据由 Hub 配置文件管理，下方服务控制仍遵循本分区的编辑权限。 | 当前凭据由 Persona 服务器配置文件管理，下方服务控制仍遵循本分区的编辑权限。 |
|  |  | ja | 現在の認証情報はハブの設定ファイルで管理されています。下のサービス操作はこのセクションの編集権限に従います。 | 現在の認証情報は Persona サーバーの設定ファイルで管理されています。下のサービス操作はこのセクションの編集権限に従います。 |
| `Add Hub` | Settings › Hub Connection page, Add Hub button (Views/Settings/HubsView.swift:28); decided label 'Add server' | en | Add Hub | Add Server |
|  |  | zh-Hans | 添加 hub | 添加服务器 |
|  |  | ja | ハブを追加 | サーバーを追加 |
| `After the hub updates, this iPhone switches to its own credentials automatically.` | Settings › Devices & Pairing › Devices, note under this device while it still uses the shared credential (App/DeviceCredentials.swift:379,411) | en | After the hub updates, this iPhone switches to its own credentials automatically. | After the Persona server updates, this iPhone switches to its own credentials automatically. |
|  |  | zh-Hans | hub 更新后，这台 iPhone 会自动换成自己的凭据。 | Persona 服务器更新后，这台 iPhone 会自动换成自己的凭据。 |
|  |  | ja | ハブを更新すると、このiPhoneは自動的に専用の認証情報に切り替わります。 | Persona サーバーを更新すると、このiPhoneは自動的に専用の認証情報に切り替わります。 |
| `All Hubs` | Agents list menu, server-group picker shown with several groups, next to the Machines picker (Views/Chats/AgentsMenus.swift:186) | en | All Hubs | All Persona Servers |
|  |  | zh-Hans | 全部 hub | 全部 Persona 服务器 |
|  |  | ja | すべてのハブ | すべての Persona サーバー |
| `Always connect to this hub through the SSH tunnel.` | pairing sheet, SSH tunnel section footer (Views/Settings/SettingsView.swift:1328) | en | Always connect to this hub through the SSH tunnel. | Always connect to this Persona server through the SSH tunnel. |
|  |  | zh-Hans | 总是经 SSH 隧道连接这台 hub。 | 总是经 SSH 隧道连接这台 Persona 服务器。 |
|  |  | ja | このハブには常にSSHトンネル経由で接続します。 | この Persona サーバーには常にSSHトンネル経由で接続します。 |
| `An SSH server this device can reach and that can reach the hub. For bastion hosts like Warpgate, write the username as user:target.` | Settings › SSH Tunnel form footer (Views/Settings/SSHTunnelView.swift:99) | en | An SSH server this device can reach and that can reach the hub. For bastion hosts like Warpgate, write the username as user:target. | An SSH server this device can reach and that can reach the Persona server. For bastion hosts like Warpgate, write the username as user:target. |
|  |  | zh-Hans | 这台设备能访问、它又能访问 hub 的 SSH 服务器。Warpgate 这类堡垒机的用户名写成 user:target。 | 这台设备能访问、它又能访问 Persona 服务器的 SSH 服务器。Warpgate 这类堡垒机的用户名写成 user:target。 |
|  |  | ja | このデバイスからアクセスでき、かつハブにアクセスできるSSHサーバーです。Warpgateのような踏み台サーバーでは、ユーザー名をuser:targetの形式で入力します。 | このデバイスからアクセスでき、かつ Persona サーバーにアクセスできるSSHサーバーです。Warpgateのような踏み台サーバーでは、ユーザー名をuser:targetの形式で入力します。 |
| `Another way to reach this same hub, such as a public domain when the paired address is a VPN one. Fill in both Cloudflare Access fields only if this address is behind Access; the token is sent to this address only.` | Settings › Hub Connection › Addresses, add-address footer (Views/Settings/HubAddressesView.swift:62) | en | Another way to reach this same hub, such as a public domain when the paired address is a VPN one. Fill in both Cloudflare Access fields only if this address is behind Access; the token is sent to this address only. | Another way to reach this same Persona server, such as a public domain when the paired address is a VPN one. Fill in both Cloudflare Access fields only if this address is behind Access; the token is sent to this address only. |
|  |  | zh-Hans | 连接同一个 hub 的另一条路，比如配对地址走 VPN 时再加一个公网域名。只有这个地址在 Cloudflare Access 后面时才需要填令牌，两项都要填；令牌只发给这个地址。 | 连接同一台 Persona 服务器的另一条路，比如配对地址走 VPN 时再加一个公网域名。只有这个地址在 Cloudflare Access 后面时才需要填令牌，两项都要填；令牌只发给这个地址。 |
|  |  | ja | 同じ hub に届く別の経路です（ペアリングしたアドレスが VPN のものなら公開ドメインなど）。Cloudflare Access のトークンは、このアドレスが Access の背後にあるときだけ両方の欄に入力してください。このアドレスにだけ送られます。 | 同じ Persona サーバーに届く別の経路です（ペアリングしたアドレスが VPN のものなら公開ドメインなど）。Cloudflare Access のトークンは、このアドレスが Access の背後にあるときだけ両方の欄に入力してください。このアドレスにだけ送られます。 |
| `Ask the person who manages this hub to allow it under Hub Admin › Devices. [Agent Sharing]` | conversation sharing sheet, next step when the device isn't allowed (Features/AgentSharing/AgentSharingGuidance.swift:32); quotes the admin page label | en | Ask the person who manages this hub to allow it under Hub Admin › Devices. | Ask the person who manages this Persona server to allow it under Server admin › Devices. |
|  |  | zh-Hans | 请管理这个 Hub 的人在 Hub Admin › Devices 中允许这台设备。 | 请管理这台 Persona 服务器的人在「服务器管理 › 设备」中允许这台设备。 |
|  |  | ja | このハブの管理者に、Hub Admin › Devices でこのデバイスを許可してもらってください。 | この Persona サーバーの管理者に、「サーバー管理 › デバイス」でこのデバイスを許可してもらってください。 |
| `Ask the person who manages this hub to assign it under Hub Admin › Sharing. [Agent Sharing]` | conversation sharing sheet, next step when nobody owns the conversation (Features/AgentSharing/AgentSharingGuidance.swift:25); quotes the admin page label | en | Ask the person who manages this hub to assign it under Hub Admin › Sharing. | Ask the person who manages this Persona server to assign it under Server admin › Sharing. |
|  |  | zh-Hans | 请管理这个 Hub 的人在 Hub Admin › Sharing 中指派这段对话的归属。 | 请管理这台 Persona 服务器的人在「服务器管理 › 会话分享」中指派这段对话的归属。 |
|  |  | ja | このハブの管理者に、Hub Admin › Sharing でこの会話の担当者を割り当ててもらってください。 | この Persona サーバーの管理者に、「サーバー管理 › 会話共有」でこの会話の担当者を割り当ててもらってください。 |
| `Ask the person who manages this hub to choose who can share this assistant's conversations, under Hub Admin › Sharing. [Agent Sharing]` | conversation sharing sheet, next step / error when the assistant has no sharing owner (Features/AgentSharing/AgentSharingGuidance.swift:39,96,194); quotes the admin page label | en | Ask the person who manages this hub to choose who can share this assistant's conversations, under Hub Admin › Sharing. | Ask the person who manages this Persona server to choose who can share this assistant's conversations, under Server admin › Sharing. |
|  |  | zh-Hans | 请管理这个 Hub 的人在 Hub Admin › Sharing 中设置谁可以分享这位助手的对话。 | 请管理这台 Persona 服务器的人在「服务器管理 › 会话分享」中设置谁可以分享这位助手的对话。 |
|  |  | ja | このハブの管理者に、Hub Admin › Sharing でこのアシスタントの会話を共有できる人を設定してもらってください。 | この Persona サーバーの管理者に、「サーバー管理 › 会話共有」でこのアシスタントの会話を共有できる人を設定してもらってください。 |
| `Ask the person who manages this hub to set a sharing address. [Agent Sharing]` | conversation sharing sheet, missing sharing address (Features/AgentSharing/AgentSharingGuidance.swift:90) | en | Ask the person who manages this hub to set a sharing address. | Ask the person who manages this Persona server to set a sharing address. |
|  |  | zh-Hans | 请管理这个 Hub 的人设置分享地址。 | 请管理这台 Persona 服务器的人设置分享地址。 |
|  |  | ja | このハブの管理者に共有アドレスを設定してもらってください。 | この Persona サーバーの管理者に共有アドレスを設定してもらってください。 |
| `Audio stays on this iPhone until 3 days after the day's final recap, 7 days at most, or the hub's audio retention when shorter. Only the text goes to Knowledge, where it is %@; the recap is kept like meeting minutes.` | all-day recording page, audio retention note (Recording/RecordingDayView.swift:109) | en | Audio stays on this iPhone until 3 days after the day's final recap, 7 days at most, or the hub's audio retention when shorter. Only the text goes to Knowledge, where it is %@; the recap is kept like meeting minutes. | Audio stays on this iPhone until 3 days after the day's final recap, 7 days at most, or the Persona server's audio retention when shorter. Only the text goes to Knowledge, where it is %@; the recap is kept like meeting minutes. |
|  |  | zh-Hans | 音频最多在这台 iPhone 上保留 7 天，即当日最终回顾生成后 3 天（以较早者为准），如果 hub 的音频保留期更短则按更短的来。只有文字会进入知识库，文字会%@；回顾的保留方式与会议纪要相同。 | 音频最多在这台 iPhone 上保留 7 天，即当日最终回顾生成后 3 天（以较早者为准），如果 Persona 服务器的音频保留期更短则按更短的来。只有文字会进入知识库，文字会%@；回顾的保留方式与会议纪要相同。 |
|  |  | ja | 音声は、その日の最終まとめから3日後、遅くとも7日後、または hub の音声保存期間が短い場合はその時点でこのiPhoneから削除されます。ナレッジに送られるのはテキストだけで、テキストは%@されます。まとめは会議の議事録と同じ期間保持されます。 | 音声は、その日の最終まとめから3日後、遅くとも7日後、または Persona サーバーの音声保存期間が短い場合はその時点でこのiPhoneから削除されます。ナレッジに送られるのはテキストだけで、テキストは%@されます。まとめは会議の議事録と同じ期間保持されます。 |
| `Avatars other than Mochi download from the hub when selected. To use an avatar’s colors, choose Match Avatar under Theme Color.` | Settings › Appearance, avatar picker footer (Views/Settings/AppearanceSettingsView.swift:150) | en | Avatars other than Mochi download from the hub when selected. To use an avatar’s colors, choose Match Avatar under Theme Color. | Avatars other than Mochi download from the Persona server when selected. To use an avatar’s colors, choose Match Avatar under Theme Color. |
|  |  | zh-Hans | 团子以外的形象在选中时从 hub 下载；想用形象的配色，在主题色里选「跟随形象」。 | 团子以外的形象在选中时从 Persona 服务器下载；想用形象的配色，在主题色里选「跟随形象」。 |
|  |  | ja | 団子以外のアバターは、選択時に hub からダウンロードされます。アバターの配色を使うには、テーマカラーで「アバターに合わせる」を選んでください。 | 団子以外のアバターは、選択時に Persona サーバーからダウンロードされます。アバターの配色を使うには、テーマカラーで「アバターに合わせる」を選んでください。 |
| `Can't find the hub this notification came from. Reconnect, then do it in the app.` | notification action failure: extension action / water reminder (App/ExtensionSystemPresentation.swift:258, App/PersonaApp.swift:704) | en | Can't find the hub this notification came from. Reconnect, then do it in the app. | Can't find the Persona server this notification came from. Reconnect, then do it in the app. |
|  |  | zh-Hans | 找不到通知所属的 hub，请重新连接后在 App 中操作。 | 找不到通知所属的 Persona 服务器，请重新连接后在 App 中操作。 |
|  |  | ja | この通知のハブが見つかりません。再接続してからアプリで操作してください。 | この通知の Persona サーバーが見つかりません。再接続してからアプリで操作してください。 |
| `Can't install on this hub` | Settings › Extensions › market, incompatible extension (Views/Settings/ExtensionMarketViews.swift:353, ExtensionsModel.swift:780) | en | Can't install on this hub | Can't install on this Persona server |
|  |  | zh-Hans | 这台 hub 装不了 | 这台 Persona 服务器装不了 |
|  |  | ja | このハブにはインストールできません | この Persona サーバーにはインストールできません |
| `Can't install on this hub: %@` | Settings › Extensions › market, incompatible extension with reason (Views/Settings/ExtensionsModel.swift:780) | en | Can't install on this hub: %1$@ | Can't install on this Persona server: %1$@ |
|  |  | zh-Hans | 这台 hub 装不了：%1$@ | 这台 Persona 服务器装不了：%1$@ |
|  |  | ja | このハブにはインストールできません：%1$@ | この Persona サーバーにはインストールできません：%1$@ |
| `Can't load it right now: open it again once connected to the hub` | Inbox connector thread, load failure (Views/Inbox/ConnectorThread/ConnectorThreadModels.swift:384) | en | Can't load it right now: open it again once connected to the hub | Can't load it right now: open it again once connected to the Persona server |
|  |  | zh-Hans | 暂时读不到：连上 hub 后再打开 | 暂时读不到：连上 Persona 服务器后再打开 |
|  |  | ja | 今は読み込めません：hub に接続してからもう一度開いてください | 今は読み込めません：Persona サーバーに接続してからもう一度開いてください |
| `Can't reach a hub group; showing older data` | Apple Watch app, offline banner when one group of servers is unreachable (PersonaWatch/PersonaWatchApp.swift:467) | en | Can't reach a hub group; showing older data | Can't reach a group of Persona servers; showing older data |
|  |  | zh-Hans | 一组 hub 暂时连不上，下面是较早的数据 | 一组 Persona 服务器暂时连不上，下面是较早的数据 |
|  |  | ja | hub グループに接続できません。古いデータを表示しています | Persona サーバーのグループに接続できません。古いデータを表示しています |
| `Can't reach the hub` | generic connection error used across the app: screen sharing, agent highlights, etc. (Modules/ScreenShare/RFBClient.swift:589, App/AgentHighlightsStore.swift:150, ~80 uses) | en | Can't reach the hub | Can't reach the Persona server |
|  |  | zh-Hans | 连不上 hub | 连不上 Persona 服务器 |
|  |  | ja | ハブに接続できません | Persona サーバーに接続できません |
| `Can't reach the hub to load this computer's config folders` | computer detail › Claude config folders, load error (Views/Settings/ClaudeDirsSection.swift:65) | en | Can't reach the hub to load this computer's config folders | Can't reach the Persona server to load this computer's config folders |
|  |  | zh-Hans | 连不上 hub，读不到这台电脑的配置目录 | 连不上 Persona 服务器，读不到这台电脑的配置目录 |
|  |  | ja | ハブに接続できず、このコンピューターの設定フォルダを読み込めません | Persona サーバーに接続できず、このコンピューターの設定フォルダを読み込めません |
| `Can't reach the hub to read its version` | Settings › Hub Version, version unreadable (Views/Settings/HubUpdateViews.swift:42) | en | Can't reach the hub to read its version | Can't reach the Persona server to read its version |
|  |  | zh-Hans | 连不上 hub，读不到它的版本 | 连不上 Persona 服务器，读不到它的版本 |
|  |  | ja | hub に接続できず、バージョンを読み取れません | Persona サーバーに接続できず、バージョンを読み取れません |
| `Can't reach the hub%@. Make sure your phone can reach it (same network or VPN).` | Siri / Shortcuts spoken error; %@ is ' (host)' (Intents/IntentSupport.swift:134,138) | en | Can't reach the hub%1$@. Make sure your phone can reach it (same network or VPN). | Can't reach the Persona server%1$@. Make sure your phone can reach it (same network or VPN). |
|  |  | zh-Hans | 连不上 hub%1$@，确认手机能访问 hub（同一个网络或 VPN）。 | 连不上 Persona 服务器%1$@，确认手机能访问服务器（同一个网络或 VPN）。 |
|  |  | ja | ハブに接続できません%1$@。iPhoneからハブにアクセスできるか確認してください（同じネットワークまたはVPN）。 | Persona サーバーに接続できません%1$@。iPhoneから Persona サーバーにアクセスできるか確認してください（同じネットワークまたはVPN）。 |
| `Can't reach the hub, so the chat stopped` | CarPlay voice chat, connection lost (Modules/Voice/CarPlay/CarPlayVoiceScreen.swift:184) | en | Can't reach the hub, so the chat stopped | Can't reach the Persona server, so the chat stopped |
|  |  | zh-Hans | 连不上 hub，对话已停 | 连不上 Persona 服务器，对话已停 |
|  |  | ja | ハブに接続できないため、チャットを停止しました | Persona サーバーに接続できないため、チャットを停止しました |
| `Can't reach the hub. Make sure your phone can reach it.` | Lark docs, connection error (Views/Feishu/Docs/FeishuDocsComponents.swift:33) | en | Can't reach the hub. Make sure your phone can reach it. | Can't reach the Persona server. Make sure your phone can reach it. |
|  |  | zh-Hans | 连不上 hub（确认手机能访问 hub） | 连不上 Persona 服务器（确认手机能访问服务器） |
|  |  | ja | ハブに接続できません（iPhoneからハブにアクセスできるか確認してください） | Persona サーバーに接続できません（iPhoneからサーバーにアクセスできるか確認してください） |
| `Can't reach the hub. Recording text will sync automatically later.` | recording sync status (Recording/RecordingSync.swift:875) | en | Can't reach the hub. Recording text will sync automatically later. | Can't reach the Persona server. Recording text will sync automatically later. |
|  |  | zh-Hans | 连不上 hub，录音的文字稍后自动同步 | 连不上 Persona 服务器，录音的文字稍后自动同步 |
|  |  | ja | ハブに接続できません。録音の文字は後で自動的に同期されます | Persona サーバーに接続できません。録音の文字は後で自動的に同期されます |
| `Can't reach the hub. That action didn't go through.` | toast when an action fails offline (App/AppModel.swift:5444,7638, App/DirectionFilings.swift:298,353) | en | Can't reach the hub. That action didn't go through. | Can't reach the Persona server. That action didn't go through. |
|  |  | zh-Hans | 连不上 hub，刚才的操作没有生效 | 连不上 Persona 服务器，刚才的操作没有生效 |
|  |  | ja | ハブに接続できないため、操作は反映されていません | Persona サーバーに接続できないため、操作は反映されていません |
| `Can't reach the hub. This refreshes automatically once it's back.` | token usage pages and computer detail, offline note (Views/Assistant/TokenCalendar.swift:445, Views/Machines/MachineDetailView.swift:534, UsageCharts.swift:278) | en | Can't reach the hub. This refreshes automatically once it's back. | Can't reach the Persona server. This refreshes automatically once it's back. |
|  |  | zh-Hans | 连不上 hub。连上后这里会自动刷新。 | 连不上 Persona 服务器。连上后这里会自动刷新。 |
|  |  | ja | ハブに接続できません。接続すると自動的に更新されます。 | Persona サーバーに接続できません。接続すると自動的に更新されます。 |
| `Can't reach the hub. Try again later.` | share extension error (Shared/ShareTargets.swift:199) | en | Can't reach the hub. Try again later. | Can't reach the Persona server. Try again later. |
|  |  | zh-Hans | 连不上 hub，稍后再试 | 连不上 Persona 服务器，稍后再试 |
|  |  | ja | hub に接続できません。しばらくしてからもう一度お試しください | Persona サーバーに接続できません。しばらくしてからもう一度お試しください |
| `Can't reach this agent's hub. Try again later.` | to-do handoff sheet error (Views/Todos/TodoHandoffSheet.swift:187) | en | Can't reach this agent's hub. Try again later. | Can't reach this agent's Persona server. Try again later. |
|  |  | zh-Hans | 连不上这个 Agent 所在的 hub，请稍后再试。 | 连不上这个 Agent 所在的 Persona 服务器，请稍后再试。 |
|  |  | ja | このエージェントのハブに接続できません。しばらくしてからもう一度お試しください。 | このエージェントの Persona サーバーに接続できません。しばらくしてからもう一度お試しください。 |
| `Can't reach this computer's hub. Try again later.` | new chat / Codex takeover error (Views/NewChat/NewChatView.swift:1079, Views/Chat/CodexTakeover.swift:37) | en | Can't reach this computer's hub. Try again later. | Can't reach the Persona server this computer is connected to. Try again later. |
|  |  | zh-Hans | 连不上这台电脑所在的 hub，请稍后再试。 | 连不上这台电脑所在的 Persona 服务器，请稍后再试。 |
|  |  | ja | このコンピューターのハブに接続できません。しばらくしてからもう一度お試しください。 | このコンピューターがつながっている Persona サーバーに接続できません。しばらくしてからもう一度お試しください。 |
| `Can't reach your hub · showing what was saved %@ [To-dos Offline]` | To-dos list, offline line with time (Features/Todos/List/TodoListActions.swift:383) | en | Can't reach your hub · showing what was saved %@ | Can't reach your Persona server · showing what was saved %@ |
|  |  | zh-Hans | 连不上你的 hub · 显示的是 %@ 保存的内容 | 连不上你的 Persona 服务器 · 显示的是 %@ 保存的内容 |
|  |  | ja | ハブに接続できません · %@ に保存した内容を表示しています | Persona サーバーに接続できません · %@ に保存した内容を表示しています |
| `Can't reach your hub · showing what was saved [To-dos Offline]` | To-dos list, offline line (Features/Todos/List/TodoListActions.swift:377) | en | Can't reach your hub · showing what was saved | Can't reach your Persona server · showing what was saved |
|  |  | zh-Hans | 连不上你的 hub · 显示的是之前保存的内容 | 连不上你的 Persona 服务器 · 显示的是之前保存的内容 |
|  |  | ja | ハブに接続できません · 保存済みの内容を表示しています | Persona サーバーに接続できません · 保存済みの内容を表示しています |
| `Can't start a new session in demo mode. Connect your own hub and try again.` | demo mode, new session refused (App/DemoHub.swift:505) | en | Can't start a new session in demo mode. Connect your own hub and try again. | Can't start a new session in demo mode. Connect your own Persona server and try again. |
|  |  | zh-Hans | 体验模式下不能新建会话：连接你自己的 hub 后再试 | 体验模式下不能新建会话：连接你自己的 Persona 服务器后再试 |
|  |  | ja | デモモードでは新しいセッションを作成できません。自分のハブに接続してからもう一度お試しください。 | デモモードでは新しいセッションを作成できません。自分の Persona サーバーに接続してからもう一度お試しください。 |
| `Cannot decrypt the saved link because the hub's local sealing key is unavailable or changed. The page is still live; republish it to mint a new copyable link. [Web Publishing]` | Settings › Published Pages, saved link can't be decrypted (Views/WebPublishing/WebPublishingText.swift:284) | en | Cannot decrypt the saved link because the hub's local sealing key is unavailable or changed. The page is still live; republish it to mint a new copyable link. | Cannot decrypt the saved link because the Persona server's local sealing key is unavailable or changed. The page is still live; republish it to mint a new copyable link. |
|  |  | zh-Hans | 无法解密已保存的链接，因为中心的本地加密密钥不可用或已更换。原网页仍可继续访问；如需再次复制链接，请重新发布以生成新链接。 | 无法解密已保存的链接，因为 Persona 服务器的本地加密密钥不可用或已更换。原网页仍可继续访问；如需再次复制链接，请重新发布以生成新链接。 |
|  |  | ja | ハブのローカル暗号化キーが利用できないか変更されたため、保存済みリンクを復号できません。ページ自体は引き続き公開されています。コピー可能な新しいリンクを発行するには再公開してください。 | Persona サーバーのローカル暗号化キーが利用できないか変更されたため、保存済みリンクを復号できません。ページ自体は引き続き公開されています。コピー可能な新しいリンクを発行するには再公開してください。 |
| `Chats and memory stay on the hub machine and never go into Knowledge.` | Health page, privacy note (Modules/Health/HealthView.swift:599); same wording as the web's health.privacy_where | en | Chats and memory stay on the hub machine and never go into Knowledge. | Chats and memory stay on the computer running the Persona server and never go into Knowledge. |
|  |  | zh-Hans | 对话和记忆都留在 hub 所在的机器上，不进知识库。 | 对话和记忆都留在运行 Persona 服务器的电脑上，不进知识库。 |
|  |  | ja | チャットとメモリはハブのマシンに残り、ナレッジには入りません。 | チャットとメモリは Persona サーバーを動かしているコンピューターに残り、ナレッジには入りません。 |
| `Chats download again from the hub when you open them.` | Settings › Storage, Agent chats row (Views/Settings/StorageView.swift:39) | en | Chats download again from the hub when you open them. | Chats download again from the Persona server when you open them. |
|  |  | zh-Hans | 打开对话时会重新从中枢下载。 | 打开对话时会重新从 Persona 服务器下载。 |
|  |  | ja | チャットを開くとハブから再度ダウンロードします。 | チャットを開くと Persona サーバーから再度ダウンロードします。 |
| `Checking schedule on hub…` | schedule editor, checking state (Features/NavigationSchedules/CronScheduleEditorView.swift:251) | en | Checking schedule on hub… | Checking schedule on the Persona server… |
|  |  | zh-Hans | 正在向 Hub 校验计划… | 正在向 Persona 服务器校验计划… |
|  |  | ja | ハブでスケジュールを確認中… | Persona サーバーでスケジュールを確認中… |
| `Checking switch status with the hub…` | toast while switching an agent (App/AppModel+AgentSwitch.swift:65) | en | Checking switch status with the hub… | Checking switch status with the Persona server… |
|  |  | zh-Hans | 正在向 Hub 确认切换状态… | 正在向 Persona 服务器确认切换状态… |
|  |  | ja | Hub で切り替え状態を確認中… | Persona サーバーで切り替え状態を確認中… |
| `Choose Bearer if the gateway only accepts Authorization: Bearer (ANTHROPIC_AUTH_TOKEN). The hub keeps only the reference and fetches the key from its provider when it's needed.` | Settings › add model provider wizard, gateway footer (Views/Settings/ProviderWizardView.swift:756) | en | Choose Bearer if the gateway only accepts Authorization: Bearer (ANTHROPIC_AUTH_TOKEN). The hub keeps only the reference and fetches the key from its provider when it's needed. | Choose Bearer if the gateway only accepts Authorization: Bearer (ANTHROPIC_AUTH_TOKEN). The Persona server keeps only the reference and fetches the key from its provider when it's needed. |
|  |  | zh-Hans | 网关只认 Authorization: Bearer（ANTHROPIC_AUTH_TOKEN）时选 Bearer。hub 只保存引用，需要 Key 时再从它的提供方取。 | 网关只认 Authorization: Bearer（ANTHROPIC_AUTH_TOKEN）时选 Bearer。Persona 服务器只保存引用，需要 Key 时再从它的提供方取。 |
|  |  | ja | ゲートウェイがAuthorization: Bearer（ANTHROPIC_AUTH_TOKEN）のみ受け付ける場合はBearerを選びます。ハブは参照だけを保存し、キーが必要になったときに提供元から取得します。 | ゲートウェイがAuthorization: Bearer（ANTHROPIC_AUTH_TOKEN）のみ受け付ける場合はBearerを選びます。Persona サーバーは参照だけを保存し、キーが必要になったときに提供元から取得します。 |
| `Choose Bearer if the gateway only accepts Authorization: Bearer (ANTHROPIC_AUTH_TOKEN). The key is stored encrypted on the hub and never sent back to apps.` | Settings › add model provider wizard, gateway footer (Views/Settings/ProviderWizardView.swift:755) | en | Choose Bearer if the gateway only accepts Authorization: Bearer (ANTHROPIC_AUTH_TOKEN). The key is stored encrypted on the hub and never sent back to apps. | Choose Bearer if the gateway only accepts Authorization: Bearer (ANTHROPIC_AUTH_TOKEN). The key is stored encrypted on the Persona server and never sent back to apps. |
|  |  | zh-Hans | 网关只认 Authorization: Bearer（ANTHROPIC_AUTH_TOKEN）时选 Bearer。Key 加密存在 hub，不会返回到客户端。 | 网关只认 Authorization: Bearer（ANTHROPIC_AUTH_TOKEN）时选 Bearer。Key 加密存在 Persona 服务器，不会返回到客户端。 |
|  |  | ja | ゲートウェイがAuthorization: Bearer（ANTHROPIC_AUTH_TOKEN）のみ受け付ける場合はBearerを選びます。Keyは暗号化してハブに保存され、クライアントには返されません。 | ゲートウェイがAuthorization: Bearer（ANTHROPIC_AUTH_TOKEN）のみ受け付ける場合はBearerを選びます。Keyは暗号化して Persona サーバーに保存され、クライアントには返されません。 |
| `closeSpace.tooOld` | close space error (Views/Chats/CloseSpace.swift:305) | en | This hub can't close spaces yet. Update it first. | This Persona server can't close spaces yet. Update it first. |
|  |  | zh-Hans | 这台 hub 还不能关闭空间，请先更新 hub。 | 这台 Persona 服务器还不能关闭空间，请先更新 Persona 服务器。 |
|  |  | ja | このハブはまだスペースを閉じられません。先にハブを更新してください。 | この Persona サーバーはまだスペースを閉じられません。先に Persona サーバーを更新してください。 |
| `Computers connected to the hub (SSH)` | Persona profile page, computers line when no names are known (Views/Assistant/AssistantProfileView.swift:144) | en | Computers connected to the hub (SSH) | Computers connected to the Persona server (SSH) |
|  |  | zh-Hans | hub 接入的各台电脑（ssh） | Persona 服务器接入的各台电脑（ssh） |
|  |  | ja | ハブに接続されたコンピューター（SSH） | Persona サーバーに接続されたコンピューター（SSH） |
| `Configure artifacts.public_origin on this hub to enable publishing static web pages and multi-file sites. [Web Publishing]` | Settings › Published Pages, publishing not set up (Views/WebPublishing/PublishedPagesView.swift:250); keeps the config key | en | Configure artifacts.public_origin on this hub to enable publishing static web pages and multi-file sites. | Configure artifacts.public_origin on this Persona server to enable publishing static web pages and multi-file sites. |
|  |  | zh-Hans | 请在此中心配置 artifacts.public_origin 后再使用静态网页与多文件站点发布功能。 | 请在这台 Persona 服务器上配置 artifacts.public_origin 后再使用静态网页与多文件站点发布功能。 |
|  |  | ja | 静的Webページや複数ファイルサイトを公開するには、このハブで artifacts.public_origin を設定してください。 | 静的Webページや複数ファイルサイトを公開するには、この Persona サーバーで artifacts.public_origin を設定してください。 |
| `Connect a hub to sync your sidebar order and visibility across devices.` | Settings › sidebar pages, sync note when not connected (Features/NavigationSchedules/SidebarPagesSettingsView.swift:140) | en | Connect a hub to sync your sidebar order and visibility across devices. | Connect a Persona server to sync your sidebar order and visibility across devices. |
|  |  | zh-Hans | 连接 Hub 后即可跨设备同步侧边栏页面顺序和显隐设置。 | 连接 Persona 服务器后即可跨设备同步侧边栏页面顺序和显隐设置。 |
|  |  | ja | ハブに接続すると、サイドバーの並び順と表示設定をデバイス間で同期できます。 | Persona サーバーに接続すると、サイドバーの並び順と表示設定をデバイス間で同期できます。 |
| `Connect a hub to view and manage integrations for this assistant. [Integrations]` | Integrations page, not connected (Features/Integrations/IntegrationsView.swift:53) | en | Connect a hub to view and manage integrations for this assistant. | Connect a Persona server to view and manage integrations for this assistant. |
|  |  | zh-Hans | 连接 Hub 后即可查看并管理此助手的集成。 | 连接 Persona 服务器后即可查看并管理此助手的集成。 |
|  |  | ja | ハブに接続すると、このアシスタントの連携を表示・管理できます。 | Persona サーバーに接続すると、このアシスタントの連携を表示・管理できます。 |
| `Connect a Lark account on the hub and your chats will show up here.` | Inbox › Lark, not connected notice (Views/Inbox/Lark/LarkConversationsView.swift:925) | en | Connect a Lark account on the hub and your chats will show up here. | Connect a Lark account on the Persona server and your chats will show up here. |
|  |  | zh-Hans | 连接 Hub 上的飞书账号后，会话会显示在这里。 | 连接 Persona 服务器上的飞书账号后，会话会显示在这里。 |
|  |  | ja | ハブでLarkアカウントを接続すると、ここにチャットが表示されます。 | Persona サーバーでLarkアカウントを接続すると、ここにチャットが表示されます。 |
| `Connect Hub` | pairing sheet title (Views/Settings/SettingsView.swift:1366) | en | Connect Hub | Connect Persona Server |
|  |  | zh-Hans | 连接 hub | 连接 Persona 服务器 |
|  |  | ja | ハブに接続 | Persona サーバーに接続 |
| `Connect My Hub` | Settings in demo mode, connect button (Views/Settings/SettingsView.swift:180, SettingsV2View.swift:170) | en | Connect My Hub | Connect My Persona Server |
|  |  | zh-Hans | 连接我的 hub | 连接我的 Persona 服务器 |
|  |  | ja | 自分のハブに接続 | 自分の Persona サーバーに接続 |
| `Connect to a Hub First` | Lark message view, not connected (Views/Inbox/Lark/LarkMessageDisplay.swift:172) | en | Connect to a Hub First | Connect to a Persona Server First |
|  |  | zh-Hans | 请先连接 Hub | 请先连接 Persona 服务器 |
|  |  | ja | 先にハブに接続してください | 先に Persona サーバーに接続してください |
| `Connect to a hub that supports model configuration by category to set it up here.` | Settings › model configuration, empty state (Views/Settings/ModelConfigurationView.swift:111) | en | Connect to a hub that supports model configuration by category to set it up here. | Connect to a Persona server that supports model configuration by category to set it up here. |
|  |  | zh-Hans | 连接支持四类模型配置的 hub 后，可在这里统一设置。 | 连接支持四类模型配置的 Persona 服务器后，可在这里统一设置。 |
|  |  | ja | カテゴリ別のモデル設定に対応したハブに接続すると、ここでまとめて設定できます。 | カテゴリ別のモデル設定に対応した Persona サーバーに接続すると、ここでまとめて設定できます。 |
| `Connected over SSH. With Persona Link, this computer connects to the hub by itself, also from other networks.` | computer detail › switch to Persona Link page (Views/Machines/LinkSwitchView.swift:128) | en | Connected over SSH. With Persona Link, this computer connects to the hub by itself, also from other networks. | Connected over SSH. With Persona Link, this computer connects to the Persona server by itself, also from other networks. |
|  |  | zh-Hans | 当前通过 SSH 连接。改用 Persona Link 后，这台电脑会自己连上 hub，换了网络也能连。 | 当前通过 SSH 连接。改用 Persona Link 后，这台电脑会自己连上 Persona 服务器，换了网络也能连。 |
|  |  | ja | SSHで接続しています。Persona Linkにすると、このコンピューターはほかのネットワークからでも自分でハブに接続します。 | SSHで接続しています。Persona Linkにすると、このコンピューターはほかのネットワークからでも自分で Persona サーバーに接続します。 |
| `Connected to Hub` | connection status popover heading (Views/ConnectionTitle.swift:91) | en | Connected to Hub | Connected to Persona Server |
|  |  | zh-Hans | 已连上 hub | 已连上 Persona 服务器 |
|  |  | ja | ハブに接続済み | Persona サーバーに接続済み |
| `Connected to hub` | Settings › Hub Connection row value (Views/Settings/SettingsEntryRows.swift:127) | en | Connected to hub | Connected to the Persona server |
|  |  | zh-Hans | 已连接 Hub | 已连接 Persona 服务器 |
|  |  | ja | ハブに接続済み | Persona サーバーに接続済み |
| `Connected to hub · via %@` | Settings › Hub Connection row value via tunnel / local proxy (Views/Settings/SettingsEntryRows.swift:123,125) | en | Connected to hub · via %1$@ | Connected to the Persona server · via %1$@ |
|  |  | zh-Hans | 已连接 hub · 经%1$@ | 已连接 Persona 服务器 · 经%1$@ |
|  |  | ja | hub に接続済み · %1$@ 経由 | Persona サーバーに接続済み · %1$@ 経由 |
| `Connected to hub · via SSH tunnel` | Settings › Hub Connection row value via SSH tunnel (Views/Settings/SettingsEntryRows.swift:127) | en | Connected to hub · via SSH tunnel | Connected to the Persona server · via SSH tunnel |
|  |  | zh-Hans | 已连接 hub · 经 SSH 隧道 | 已连接 Persona 服务器 · 经 SSH 隧道 |
|  |  | ja | ハブに接続済み・SSHトンネル経由 | Persona サーバーに接続済み・SSHトンネル経由 |
| `Connected to the hub through the local proxy` | Settings › Local Proxy status (Views/Settings/LocalProxyView.swift:25) | en | Connected to the hub through the local proxy | Connected to the Persona server through the local proxy |
|  |  | zh-Hans | 正在经本机代理连 hub | 正在经本机代理连 Persona 服务器 |
|  |  | ja | ローカルプロキシ経由でハブに接続中 | ローカルプロキシ経由で Persona サーバーに接続中 |
| `Connected to the hub through the tunnel` | Settings › in-app tunnel status (Views/Settings/InAppTunnelView.swift:112) | en | Connected to the hub through the tunnel | Connected to the Persona server through the tunnel |
|  |  | zh-Hans | 正在经隧道连 hub | 正在经隧道连 Persona 服务器 |
|  |  | ja | トンネル経由で hub に接続中 | トンネル経由で Persona サーバーに接続中 |
| `Connected to the hub via SSH tunnel` | Settings › SSH Tunnel status (Views/Settings/SSHTunnelView.swift:25) | en | Connected to the hub via SSH tunnel | Connected to the Persona server via SSH tunnel |
|  |  | zh-Hans | 正在经 SSH 隧道连 hub | 正在经 SSH 隧道连 Persona 服务器 |
|  |  | ja | SSHトンネル経由でハブに接続中 | SSHトンネル経由で Persona サーバーに接続中 |
| `Connects the tunnel, then reaches the hub through it once.` | Settings › in-app tunnel, test button footer (Views/Settings/InAppTunnelView.swift:102) | en | Connects the tunnel, then reaches the hub through it once. | Connects the tunnel, then reaches the Persona server through it once. |
|  |  | zh-Hans | 会连上隧道，再经隧道访问一次 hub。 | 会连上隧道，再经隧道访问一次 Persona 服务器。 |
|  |  | ja | トンネルに接続し、トンネル経由で hub に一度アクセスします。 | トンネルに接続し、トンネル経由で Persona サーバーに一度アクセスします。 |
| `Connects through the proxy to the hub's address and checks that the hub answers.` | Settings › Local Proxy, test button footer (Views/Settings/LocalProxyView.swift:134) | en | Connects through the proxy to the hub's address and checks that the hub answers. | Connects through the proxy to the Persona server's address and checks that the server answers. |
|  |  | zh-Hans | 会经代理连到 hub 的地址，并检查 hub 是否应答。 | 会经代理连到 Persona 服务器的地址，并检查服务器是否应答。 |
|  |  | ja | プロキシ経由でハブのアドレスに接続し、ハブが応答するかを確認します。 | プロキシ経由で Persona サーバーのアドレスに接続し、サーバーが応答するかを確認します。 |
| `Conversations with your contacts and ones you've replied to go into the knowledge base and Inbox (sorted like Lark), where the assistant can search and summarize them. Verification codes are masked. Turning this off stops it right away; to delete what's stored on the hub, turn it off first.` | Messages page, AI sorting footer (Views/Messages/MessagesViews.swift:82) | en | Conversations with your contacts and ones you've replied to go into the knowledge base and Inbox (sorted like Lark), where the assistant can search and summarize them. Verification codes are masked. Turning this off stops it right away; to delete what's stored on the hub, turn it off first. | Conversations with your contacts and ones you've replied to go into the knowledge base and Inbox (sorted like Lark), where the assistant can search and summarize them. Verification codes are masked. Turning this off stops it right away; to delete what's stored on the Persona server, turn it off first. |
|  |  | zh-Hans | 通讯录里的人和你回复过的会话会进知识库和收件箱（和飞书一样分拣），助手能查、能总结；验证码会打码。关掉立刻停止；要删 hub 上已存的，先关掉。 | 通讯录里的人和你回复过的会话会进知识库和收件箱（和飞书一样分拣），助手能查、能总结；验证码会打码。关掉立刻停止；要删 Persona 服务器上已存的，先关掉。 |
|  |  | ja | 連絡先の人や返信したことのある会話はナレッジと受信トレイに入り（Larkと同じく仕分けされます）、アシスタントが検索・要約できます。確認コードは伏せ字になります。オフにするとすぐに停止します。ハブに保存済みのデータを削除するには、先にオフにしてください。 | 連絡先の人や返信したことのある会話はナレッジと受信トレイに入り（Larkと同じく仕分けされます）、アシスタントが検索・要約できます。確認コードは伏せ字になります。オフにするとすぐに停止します。Persona サーバーに保存済みのデータを削除するには、先にオフにしてください。 |
| `Copy the pairing link from hub setup or from Devices › Connect a new device on a connected device.` | Apple Vision Pro welcome screen and pairing sheet, pairing hint (Views/Settings/SettingsView.swift:1008, visionOS only) | en | Copy the pairing link from hub setup or from Devices › Connect a new device on a connected device. | Copy the pairing link from Persona server setup or from Devices › Connect a new device on a connected device. |
|  |  | zh-Hans | 从 hub 的安装界面复制配对链接，也可以在已连接设备的「设备 › 连接新设备」中复制。 | 从 Persona 服务器的安装界面复制配对链接，也可以在已连接设备的「设备 › 连接新设备」中复制。 |
|  |  | ja | hub のセットアップ画面、または接続済みデバイスの「デバイス › 新しいデバイスを接続」からペアリングリンクをコピーしてください。 | Persona サーバーのセットアップ画面、または接続済みデバイスの「デバイス › 新しいデバイスを接続」からペアリングリンクをコピーしてください。 |
| `Couldn't ask the hub for a new recap: %@` | all-day recording, recap retry failure toast (Recording/RecordingDayRecap.swift:826) | en | Couldn't ask the hub for a new recap: %@ | Couldn't ask the Persona server for a new recap: %@ |
|  |  | zh-Hans | 没能请 hub 重新写当日回顾：%@ | 没能请 Persona 服务器重新写当日回顾：%@ |
|  |  | ja | ハブに1日のまとめの再作成を依頼できませんでした：%@ | Persona サーバーに1日のまとめの再作成を依頼できませんでした：%@ |
| `Couldn't ask the hub for new minutes: %@` | meeting minutes, redo failure toast (Recording/RecordingMinutesView.swift:261) | en | Couldn't ask the hub for new minutes: %1$@ | Couldn't ask the Persona server for new minutes: %1$@ |
|  |  | zh-Hans | 没能请 hub 重新整理纪要：%1$@ | 没能请 Persona 服务器重新整理纪要：%1$@ |
|  |  | ja | hubに議事録の再作成を依頼できませんでした：%1$@ | Persona サーバーに議事録の再作成を依頼できませんでした：%1$@ |
| `Couldn't check with the hub (%@).` | Settings › Notifications › background push health reason (App/PushHealth.swift:121) | en | Couldn't check with the hub (%@). | Couldn't check with the Persona server (%@). |
|  |  | zh-Hans | 没能向 hub 确认（%@）。 | 没能向 Persona 服务器确认（%@）。 |
|  |  | ja | hub に確認できませんでした（%@）。 | Persona サーバーに確認できませんでした（%@）。 |
| `Couldn't confirm the link was removed. The hub may need an update.` | Knowledge, unlink failure (Views/Knowledge/KnowledgeView.swift:1338) | en | Couldn't confirm the link was removed. The hub may need an update. | Couldn't confirm the link was removed. The Persona server may need an update. |
|  |  | zh-Hans | 无法确认关联已移除。可能需要更新中枢。 | 无法确认关联已移除。可能需要更新 Persona 服务器。 |
|  |  | ja | リンクが解除されたことを確認できませんでした。ハブの更新が必要な可能性があります。 | リンクが解除されたことを確認できませんでした。Persona サーバーの更新が必要な可能性があります。 |
| `Couldn't get credentials for the watch. Check your network and try again; if the hub is too old, update it first.` | Settings › Devices & Pairing, Sync to Apple Watch failure toast (Views/Settings/SettingsHomeSections.swift:124) | en | Couldn't get credentials for the watch. Check your network and try again; if the hub is too old, update it first. | Couldn't get credentials for the watch. Check your network and try again; if the Persona server is too old, update it first. |
|  |  | zh-Hans | 没能给手表拿到凭据：检查网络后再试；hub 版本太旧时先更新 hub | 没能给手表拿到凭据：检查网络后再试；Persona 服务器版本太旧时先更新它 |
|  |  | ja | Apple Watch用の認証情報を取得できませんでした。ネットワークを確認して再試行してください。ハブが古い場合は先にハブをアップデートしてください | Apple Watch用の認証情報を取得できませんでした。ネットワークを確認して再試行してください。Persona サーバーが古い場合は先にアップデートしてください |
| `Couldn't Reach Hub` | port forwarding error title (Code/PortForwarder.swift:46) | en | Couldn't Reach Hub | Couldn't Reach Persona Server |
|  |  | zh-Hans | 无法连接 hub | 无法连接 Persona 服务器 |
|  |  | ja | ハブに接続できません | Persona サーバーに接続できません |
| `Couldn't reach the hub. Check the connection and retry.` | meeting conversation / photos error (Recording/MeetingConversation.swift:547, MeetingPhotos.swift:506) | en | Couldn't reach the hub. Check the connection and retry. | Couldn't reach the Persona server. Check the connection and retry. |
|  |  | zh-Hans | 连不上 hub。检查网络后重试。 | 连不上 Persona 服务器。检查网络后重试。 |
|  |  | ja | ハブに接続できませんでした。接続を確認して再試行してください。 | Persona サーバーに接続できませんでした。接続を確認して再試行してください。 |
| `Couldn't reach the hub. Check the connection and try again.` | Settings › avatar upload error (Views/Settings/AvatarUploadModel.swift:724) | en | Couldn't reach the hub. Check the connection and try again. | Couldn't reach the Persona server. Check the connection and try again. |
|  |  | zh-Hans | 连不上 hub，检查连接后再试一次。 | 连不上 Persona 服务器，检查连接后再试一次。 |
|  |  | ja | ハブに接続できませんでした。接続を確認して、もう一度お試しください。 | Persona サーバーに接続できませんでした。接続を確認して、もう一度お試しください。 |
| `Couldn't reach the hub. Check your connection and try again.` | sidebar navigation save error (Features/NavigationSchedules/SidebarNavigationController.swift:528) | en | Couldn't reach the hub. Check your connection and try again. | Couldn't reach the Persona server. Check your connection and try again. |
|  |  | zh-Hans | 无法连接到 Hub，请检查网络后重试。 | 无法连接到 Persona 服务器，请检查网络后重试。 |
|  |  | ja | ハブに接続できませんでした。接続を確認してもう一度お試しください。 | Persona サーバーに接続できませんでした。接続を確認してもう一度お試しください。 |
| `Couldn't reach the hub. Check your connection and try again. [Integrations Error]` | Integrations error (Features/Integrations/IntegrationsPresentation.swift:339) | en | Couldn't reach the hub. Check your connection and try again. | Couldn't reach the Persona server. Check your connection and try again. |
|  |  | zh-Hans | 无法连接到 Hub，请检查网络后重试。 | 无法连接到 Persona 服务器，请检查网络后重试。 |
|  |  | ja | ハブに接続できませんでした。接続を確認してもう一度お試しください。 | Persona サーバーに接続できませんでした。接続を確認してもう一度お試しください。 |
| `Couldn't reach the hub. Check your network and try again.` | port forwarding error detail (Code/PortForwarder.swift:66) | en | Couldn't reach the hub. Check your network and try again. | Couldn't reach the Persona server. Check your network and try again. |
|  |  | zh-Hans | 连不上 hub，请检查网络后重试。 | 连不上 Persona 服务器，请检查网络后重试。 |
|  |  | ja | ハブに接続できませんでした。ネットワークを確認してもう一度お試しください。 | Persona サーバーに接続できませんでした。ネットワークを確認してもう一度お試しください。 |
| `Couldn't read the hub's providers: %@. You can use a custom compatible gateway for now.` | Settings › add model provider wizard, provider list error (Views/Settings/ProviderWizardView.swift:427) | en | Couldn't read the hub's providers: %1$@. You can use a custom compatible gateway for now. | Couldn't read the Persona server's providers: %1$@. You can use a custom compatible gateway for now. |
|  |  | zh-Hans | 读不到 hub 提供的供应商：%1$@。可以先用自定义兼容网关。 | 读不到 Persona 服务器提供的供应商：%1$@。可以先用自定义兼容网关。 |
|  |  | ja | hub のプロバイダーを読み込めません：%1$@。まずはカスタム互換ゲートウェイを使えます。 | Persona サーバーのプロバイダーを読み込めません：%1$@。まずはカスタム互換ゲートウェイを使えます。 |
| `Couldn't read the whole video segment, or the server doesn't support streaming. Try again or update the hub.` | chat video playback error (Views/Chat/VideoFileResource.swift:72); en 'the server' and zh '服务端' both mean the hub | en | Couldn't read the whole video segment, or the server doesn't support streaming. Try again or update the hub. | Couldn't read the whole video segment, or the Persona server doesn't support streaming. Try again or update the Persona server. |
|  |  | zh-Hans | 视频片段读取不完整或服务端不支持按需播放，请重试或更新 hub | 视频片段读取不完整或 Persona 服务器不支持按需播放，请重试或更新 Persona 服务器 |
|  |  | ja | ビデオの一部を読み込めなかったか、サーバーがストリーミング再生に対応していません。もう一度試すか、ハブをアップデートしてください。 | ビデオの一部を読み込めなかったか、Persona サーバーがストリーミング再生に対応していません。もう一度試すか、Persona サーバーをアップデートしてください。 |
| `Couldn't save: can't reach the hub, nothing was saved` | computer detail › engine picker, save failure (Views/Machines/EngineSelectionModel.swift:178) | en | Couldn't save: can't reach the hub, nothing was saved | Couldn't save: can't reach the Persona server, nothing was saved |
|  |  | zh-Hans | 保存失败：连不上 hub，没有保存 | 保存失败：连不上 Persona 服务器，没有保存 |
|  |  | ja | 保存できませんでした：hub に接続できず、保存されていません | 保存できませんでした：Persona サーバーに接続できず、保存されていません |
| `Couldn’t switch to “%@” on the hub: %@` | Persona (avatar persona) switch error (Persona/PersonaStore.swift:545) | en | Couldn’t switch to “%1$@” on the hub: %2$@ | Couldn’t switch to “%1$@” on the Persona server: %2$@ |
|  |  | zh-Hans | 没能在 hub 上换成「%1$@」：%2$@ | 没能在 Persona 服务器上换成「%1$@」：%2$@ |
|  |  | ja | hub で「%1$@」に切り替えられませんでした：%2$@ | Persona サーバーで「%1$@」に切り替えられませんでした：%2$@ |
| `Credentials are stored encrypted on the hub and only given to this channel. You may need to pair once afterward; whoever pairs becomes this channel's owner.` | Settings › Channels, credentials footer (Views/Settings/ChannelsViews.swift:312) | en | Credentials are stored encrypted on the hub and only given to this channel. You may need to pair once afterward; whoever pairs becomes this channel's owner. | Credentials are stored encrypted on the Persona server and only given to this channel. You may need to pair once afterward; whoever pairs becomes this channel's owner. |
|  |  | zh-Hans | 凭据加密存在 hub 上，只交给这个渠道；之后可能还要配对一次，配对的人就是这个渠道的主人。 | 凭据加密存在 Persona 服务器上，只交给这个渠道；之后可能还要配对一次，配对的人就是这个渠道的主人。 |
|  |  | ja | 認証情報は暗号化してハブに保存され、このチャネルにのみ渡されます。その後ペアリングが必要な場合があり、ペアリングした人がこのチャネルの所有者になります。 | 認証情報は暗号化して Persona サーバーに保存され、このチャネルにのみ渡されます。その後ペアリングが必要な場合があり、ペアリングした人がこのチャネルの所有者になります。 |
| `Current hub: %@` | VoiceOver label of the server-group switcher (DesignSystem/HubComponents.swift:80) | en | Current hub: %1$@ | Current Persona server: %1$@ |
|  |  | zh-Hans | 当前 hub：%1$@ | 当前 Persona 服务器：%1$@ |
|  |  | ja | 現在のハブ：%1$@ | 現在の Persona サーバー：%1$@ |
| `Current hub: %@, ` | VoiceOver label of the Agents list menu, read before 'Current machine' (Views/Chats/AgentsMenus.swift:120) | en | Current hub: %1$@,  | Current Persona server: %1$@,  |
|  |  | zh-Hans | 当前 hub：%1$@， | 当前 Persona 服务器：%1$@， |
|  |  | ja | 現在のハブ：%1$@、 | 現在の Persona サーバー：%1$@、 |
| `Data is read and charted only on this device and never sent to the hub.` | Health page, trends privacy note (Modules/Health/HealthTrendsSection.swift:33) | en | Data is read and charted only on this device and never sent to the hub. | Data is read and charted only on this device and never sent to the Persona server. |
|  |  | zh-Hans | 数据只在这台设备上读取和绘制，不会发给 hub。 | 数据只在这台设备上读取和绘制，不会发给 Persona 服务器。 |
|  |  | ja | データはこのデバイスでのみ読み取り、グラフ表示されます。hubには送信されません。 | データはこのデバイスでのみ読み取り、グラフ表示されます。Persona サーバーには送信されません。 |
| `Delete Messages Stored on Hub` | Messages page menu item (Views/Messages/MessagesViews.swift:74) | en | Delete Messages Stored on Hub | Delete Messages Stored on Persona Server |
|  |  | zh-Hans | 删除 hub 上已存的信息 | 删除 Persona 服务器上已存的信息 |
|  |  | ja | ハブ上のメッセージを削除 | Persona サーバー上のメッセージを削除 |
| `Delete messages stored on the hub?` | Messages page, delete confirmation title (Views/Messages/MessagesViews.swift:92) | en | Delete messages stored on the hub? | Delete messages stored on the Persona server? |
|  |  | zh-Hans | 删除 hub 上已存的信息？ | 删除 Persona 服务器上已存的信息？ |
|  |  | ja | ハブに保存されたメッセージを削除しますか？ | Persona サーバーに保存されたメッセージを削除しますか？ |
| `Deploy a newer hub to see this computer's token usage here.` | computer detail › token usage chart, old server (Views/Machines/UsageCharts.swift:37) | en | Deploy a newer hub to see this computer's token usage here. | Deploy a newer version of the Persona server to see this computer's token usage here. |
|  |  | zh-Hans | 部署新版本的 hub 后，这里会显示这台电脑的 token 用量。 | 部署新版本的 Persona 服务器后，这里会显示这台电脑的 token 用量。 |
|  |  | ja | 新しい hub をデプロイすると、このコンピュータのトークン使用量がここに表示されます。 | 新しいバージョンの Persona サーバーをデプロイすると、このコンピュータのトークン使用量がここに表示されます。 |
| `Device-code authorization is stored encrypted on the hub; it's forgotten when you switch to gh on a computer.` | Settings › GitHub sign-in, device-code footer (Views/Settings/GitHubAuthViews.swift:78) | en | Device-code authorization is stored encrypted on the hub; it's forgotten when you switch to gh on a computer. | Device-code authorization is stored encrypted on the Persona server; it's forgotten when you switch to gh on a computer. |
|  |  | zh-Hans | 设备码登录的授权加密存在 hub 上；改用电脑上的 gh 登录时会忘掉。 | 设备码登录的授权加密存在 Persona 服务器上；改用电脑上的 gh 登录时会忘掉。 |
|  |  | ja | デバイスコードでの認可は暗号化してハブに保存されます。コンピューターのghに切り替えると破棄されます。 | デバイスコードでの認可は暗号化して Persona サーバーに保存されます。コンピューターのghに切り替えると破棄されます。 |
| `Devices & Hub` | Settings (v2) category title (Views/Settings/SettingsV2Registry.swift:49) | en | Devices & Hub | Devices & Persona Server |
|  |  | zh-Hans | 设备与 Hub | 设备与 Persona 服务器 |
|  |  | ja | デバイスとハブ | デバイスと Persona サーバー |
| `Disconnect All Hubs` | Settings › Devices & Pairing, disconnect button with several servers (Views/Settings/SettingsHomeSections.swift:94) | en | Disconnect All Hubs | Disconnect All Persona Servers |
|  |  | zh-Hans | 断开所有 hub | 断开所有 Persona 服务器 |
|  |  | ja | すべてのハブを切断 | すべての Persona サーバーを切断 |
| `Disconnect and Forget Hub` | Settings › Devices & Pairing and Hub Connection page, disconnect button (Views/Settings/SettingsHomeSections.swift:94, HubsView.swift:175) | en | Disconnect and Forget Hub | Disconnect and Forget Persona Server |
|  |  | zh-Hans | 断开并忘记 Hub | 断开并忘记 Persona 服务器 |
|  |  | ja | Hub を切断して削除 | Persona サーバーを切断して削除 |
| `Disconnect This Hub` | Settings › Hub Connection page, context menu and confirm button for one server in a group (Views/Settings/HubsView.swift:57,92) | en | Disconnect This Hub | Disconnect This Server |
|  |  | zh-Hans | 断开这台 hub | 断开这台服务器 |
|  |  | ja | このハブを切断 | このサーバーを切断 |
| `Disconnected from the hub too long; stopped, and starts again once connected` | Settings › Extensions, extension state after a lease expires (Views/Settings/ExtensionsModel.swift:122) | en | Disconnected from the hub too long; stopped, and starts again once connected | Disconnected from the Persona server too long; stopped, and starts again once connected |
|  |  | zh-Hans | 和 hub 断开太久，程序已停，连上后会再启动 | 和 Persona 服务器断开太久，程序已停，连上后会再启动 |
|  |  | ja | ハブとの切断が長すぎたため停止しました。接続すると再起動します | Persona サーバーとの切断が長すぎたため停止しました。接続すると再起動します |
| `Disconnected from this hub. The message wasn't sent.` | Lark outbox, send failed (Views/Inbox/Lark/LarkOutboxIdentity.swift:28) | en | Disconnected from this hub. The message wasn't sent. | Disconnected from this Persona server. The message wasn't sent. |
|  |  | zh-Hans | 已断开此 Hub，消息未发送 | 已断开此 Persona 服务器，消息未发送 |
|  |  | ja | このハブとの接続を解除したため、メッセージは送信されていません。 | この Persona サーバーとの接続を解除したため、メッセージは送信されていません。 |
| `Doesn't change System Settings; turns off after 30 minutes without the hub` | computer page, keep-awake option detail (Views/Machines/ComputerSection.swift:314) | en | Doesn't change System Settings; turns off after 30 minutes without the hub | Doesn't change System Settings; turns off after 30 minutes without the Persona server |
|  |  | zh-Hans | 不改系统设置，和 hub 断开 30 分钟后自动恢复 | 不改系统设置，和 Persona 服务器断开 30 分钟后自动恢复 |
|  |  | ja | システム設定は変更しません。ハブとの接続が30分切れると元に戻ります | システム設定は変更しません。Persona サーバーとの接続が30分切れると元に戻ります |
| `Each computer fetches the key as soon as it connects, so it still starts while the hub can't be reached. Off: a computer fetches it the first time it needs it.` | Settings › model provider › Computers page, prefetch toggle footer (Views/Settings/ProviderComputersPage.swift:136) | en | Each computer fetches the key as soon as it connects, so it still starts while the hub can't be reached. Off: a computer fetches it the first time it needs it. | Each computer fetches the key as soon as it connects, so it still starts while the Persona server can't be reached. Off: a computer fetches it the first time it needs it. |
|  |  | zh-Hans | 电脑一连上就取 Key，hub 连不上时也照样能启动。关掉：电脑第一次用到时才取。 | 电脑一连上就取 Key，Persona 服务器连不上时也照样能启动。关掉：电脑第一次用到时才取。 |
|  |  | ja | 接続した時点でキーを取得するので、ハブに届かないときも起動できます。オフ：初めて必要になったときに取得します。 | 接続した時点でキーを取得するので、Persona サーバーに届かないときも起動できます。オフ：初めて必要になったときに取得します。 |
| `Enter a market's address: an https://… index, github:owner/repo (a private repo needs a read-only token; a public one is rate-limited less by GitHub with one) or git:… (uses the hub machine's SSH credentials).` | Settings › Extensions › add market alert (Views/Settings/ExtensionMarketViews.swift:620) | en | Enter a market's address: an https://… index, github:owner/repo (a private repo needs a read-only token; a public one is rate-limited less by GitHub with one) or git:… (uses the hub machine's SSH credentials). | Enter a market's address: an https://… index, github:owner/repo (a private repo needs a read-only token; a public one is rate-limited less by GitHub with one) or git:… (uses the SSH credentials of the computer running the Persona server). |
|  |  | zh-Hans | 填一个市场的地址：https://… 的索引、github:owner/repo（私有仓库要一个只读 token，公开的填了也不容易被 GitHub 限流），或 git:…（用 hub 机器的 SSH 凭据）。 | 填一个市场的地址：https://… 的索引、github:owner/repo（私有仓库要一个只读 token，公开的填了也不容易被 GitHub 限流），或 git:…（用运行 Persona 服务器的电脑的 SSH 凭据）。 |
|  |  | ja | マーケットのアドレスを入力します：https://…のインデックス、github:owner/repo（プライベートリポジトリには読み取り専用トークンが必要。公開リポジトリでもトークンがあればGitHubのレート制限を受けにくくなります）、またはgit:…（ハブのマシンのSSH認証情報を使用）。 | マーケットのアドレスを入力します：https://…のインデックス、github:owner/repo（プライベートリポジトリには読み取り専用トークンが必要。公開リポジトリでもトークンがあればGitHubのレート制限を受けにくくなります）、またはgit:…（Persona サーバーを動かしているコンピューターのSSH認証情報を使用）。 |
| `Enter a valid HTTPS hub address` | pairing sheet, password sign-in error (Shared/PasswordLogin.swift:17) | en | Enter a valid HTTPS hub address | Enter a valid Persona server address (HTTPS) |
|  |  | zh-Hans | 请输入有效的 HTTPS hub 地址 | 请输入有效的 Persona 服务器地址（HTTPS） |
|  |  | ja | 有効な HTTPS ハブアドレスを入力してください | 有効な Persona サーバーのアドレス（HTTPS）を入力してください |
| `Enter an address compatible with the selected protocol. The hub keeps only the reference and fetches the key from its provider when it's needed.` | Settings › model launchers, address field footer (Views/Settings/ModelLaunchersView.swift:819,821) | en | Enter an address compatible with the selected protocol. The hub keeps only the reference and fetches the key from its provider when it's needed. | Enter an address compatible with the selected protocol. The Persona server keeps only the reference and fetches the key from its provider when it's needed. |
|  |  | zh-Hans | 填写所选协议兼容的地址。hub 只保存引用，需要 Key 时再从它的提供方取。 | 填写所选协议兼容的地址。Persona 服务器只保存引用，需要 Key 时再从它的提供方取。 |
|  |  | ja | 選択したプロトコルに対応するアドレスを入力してください。ハブは参照だけを保存し、キーが必要になったときに提供元から取得します。 | 選択したプロトコルに対応するアドレスを入力してください。Persona サーバーは参照だけを保存し、キーが必要になったときに提供元から取得します。 |
| `Enter an address compatible with the selected protocol. The hub keeps only the reference and fetches the key from its provider when it's needed. Choose Bearer if the gateway only accepts Authorization: Bearer (ANTHROPIC_AUTH_TOKEN).` | Settings › model launchers, address field footer (Views/Settings/ModelLaunchersView.swift:819,821) | en | Enter an address compatible with the selected protocol. The hub keeps only the reference and fetches the key from its provider when it's needed. Choose Bearer if the gateway only accepts Authorization: Bearer (ANTHROPIC_AUTH_TOKEN). | Enter an address compatible with the selected protocol. The Persona server keeps only the reference and fetches the key from its provider when it's needed. Choose Bearer if the gateway only accepts Authorization: Bearer (ANTHROPIC_AUTH_TOKEN). |
|  |  | zh-Hans | 填写所选协议兼容的地址。hub 只保存引用，需要 Key 时再从它的提供方取。网关只认 Authorization: Bearer（ANTHROPIC_AUTH_TOKEN）时选 Bearer。 | 填写所选协议兼容的地址。Persona 服务器只保存引用，需要 Key 时再从它的提供方取。网关只认 Authorization: Bearer（ANTHROPIC_AUTH_TOKEN）时选 Bearer。 |
|  |  | ja | 選択したプロトコルに対応するアドレスを入力してください。ハブは参照だけを保存し、キーが必要になったときに提供元から取得します。ゲートウェイがAuthorization: Bearer（ANTHROPIC_AUTH_TOKEN）のみ受け付ける場合はBearerを選択してください。 | 選択したプロトコルに対応するアドレスを入力してください。Persona サーバーは参照だけを保存し、キーが必要になったときに提供元から取得します。ゲートウェイがAuthorization: Bearer（ANTHROPIC_AUTH_TOKEN）のみ受け付ける場合はBearerを選択してください。 |
| `Enter an address compatible with the selected protocol. The key is stored encrypted on the hub and never sent back to clients.` | Settings › model launchers, address field footer (Views/Settings/ModelLaunchersView.swift:818,820) | en | Enter an address compatible with the selected protocol. The key is stored encrypted on the hub and never sent back to clients. | Enter an address compatible with the selected protocol. The key is stored encrypted on the Persona server and never sent back to clients. |
|  |  | zh-Hans | 填写所选协议兼容的地址。Key 加密存在 hub，不会返回到客户端。 | 填写所选协议兼容的地址。Key 加密存在 Persona 服务器，不会返回到客户端。 |
|  |  | ja | 選択したプロトコルに対応するアドレスを入力してください。Keyは暗号化されてハブに保存され、クライアントには返されません。 | 選択したプロトコルに対応するアドレスを入力してください。Keyは暗号化されて Persona サーバーに保存され、クライアントには返されません。 |
| `Enter an address compatible with the selected protocol. The key is stored encrypted on the hub and never sent back to clients. Choose Bearer if the gateway only accepts Authorization: Bearer (ANTHROPIC_AUTH_TOKEN).` | Settings › model launchers, address field footer (Views/Settings/ModelLaunchersView.swift:818,820) | en | Enter an address compatible with the selected protocol. The key is stored encrypted on the hub and never sent back to clients. Choose Bearer if the gateway only accepts Authorization: Bearer (ANTHROPIC_AUTH_TOKEN). | Enter an address compatible with the selected protocol. The key is stored encrypted on the Persona server and never sent back to clients. Choose Bearer if the gateway only accepts Authorization: Bearer (ANTHROPIC_AUTH_TOKEN). |
|  |  | zh-Hans | 填写所选协议兼容的地址。Key 加密存在 hub，不会返回到客户端。网关只认 Authorization: Bearer（ANTHROPIC_AUTH_TOKEN）时选 Bearer。 | 填写所选协议兼容的地址。Key 加密存在 Persona 服务器，不会返回到客户端。网关只认 Authorization: Bearer（ANTHROPIC_AUTH_TOKEN）时选 Bearer。 |
|  |  | ja | 選択したプロトコルに対応するアドレスを入力してください。Keyは暗号化されてハブに保存され、クライアントには返されません。ゲートウェイがAuthorization: Bearer（ANTHROPIC_AUTH_TOKEN）のみ受け付ける場合はBearerを選択してください。 | 選択したプロトコルに対応するアドレスを入力してください。Keyは暗号化されて Persona サーバーに保存され、クライアントには返されません。ゲートウェイがAuthorization: Bearer（ANTHROPIC_AUTH_TOKEN）のみ受け付ける場合はBearerを選択してください。 |
| `Every message is stored. Leave the days empty to keep them as long as the deciding rule or the hub's text retention says.` | Settings › Knowledge selection, keep-all chat hint (Views/Settings/KnowledgeSelectionModel.swift:262) | en | Every message is stored. Leave the days empty to keep them as long as the deciding rule or the hub's text retention says. | Every message is stored. Leave the days empty to keep them as long as the deciding rule or the Persona server's text retention says. |
|  |  | zh-Hans | 保存每条消息。天数留空时，按决定它的规则或 hub 的文本保留期保存。 | 保存每条消息。天数留空时，按决定它的规则或 Persona 服务器的文本保留期保存。 |
|  |  | ja | すべてのメッセージを保存します。日数を空欄にすると、適用されるルールまたはハブのテキスト保持期間に従います。 | すべてのメッセージを保存します。日数を空欄にすると、適用されるルールまたは Persona サーバーのテキスト保持期間に従います。 |
| `Final recap of what reached the hub in time` | all-day recording, recap kind label (Recording/RecordingDayView.swift:452) | en | Final recap of what reached the hub in time | Final recap of what reached the Persona server in time |
|  |  | zh-Hans | 按时送到 hub 的内容写成的最终回顾 | 按时送到 Persona 服务器的内容写成的最终回顾 |
|  |  | ja | 期限までにハブに届いた内容による最終的なまとめ | 期限までに Persona サーバーに届いた内容による最終的なまとめ |
| `For a hub published through Cloudflare Access: the app sends this service token with every request to %@, and only there. It's kept with this hub's pairing in the keychain.` | Settings › Hub Connection › Cloudflare Access page footer (Views/Settings/CloudflareAccessView.swift:83) | en | For a hub published through Cloudflare Access: the app sends this service token with every request to %1$@, and only there. It's kept with this hub's pairing in the keychain. | For a Persona server published through Cloudflare Access: the app sends this service token with every request to %1$@, and only there. It's kept with this Persona server's pairing in the keychain. |
|  |  | zh-Hans | 用于通过 Cloudflare Access 发布的 hub：App 发往 %1$@ 的每个请求都带上这个服务令牌，不会发到别处。它和这台 hub 的配对一起保存在钥匙串里。 | 用于通过 Cloudflare Access 发布的 Persona 服务器：App 发往 %1$@ 的每个请求都带上这个服务令牌，不会发到别处。它和这台 Persona 服务器的配对一起保存在钥匙串里。 |
|  |  | ja | Cloudflare Access 経由で公開しているハブ用です。アプリは %1$@ へのすべてのリクエストにこのサービストークンを付け、ほかには送りません。このハブのペアリングと一緒にキーチェーンに保存されます。 | Cloudflare Access 経由で公開している Persona サーバー用です。アプリは %1$@ へのすべてのリクエストにこのサービストークンを付け、ほかには送りません。この Persona サーバーのペアリングと一緒にキーチェーンに保存されます。 |
| `For a more accurate transcript, the hub is listening to the whole recording again. The minutes come right after.` | meeting minutes, re-transcribing status (Recording/RecordingMinutesView.swift:360) | en | For a more accurate transcript, the hub is listening to the whole recording again. The minutes come right after. | For a more accurate transcript, the Persona server is listening to the whole recording again. The minutes come right after. |
|  |  | zh-Hans | 为了转写更准，hub 正在把整场录音再听一遍，听完就写纪要。 | 为了转写更准，Persona 服务器正在把整场录音再听一遍，听完就写纪要。 |
|  |  | ja | より正確な文字起こしのため、hubが録音全体をもう一度聞いています。終わるとすぐに議事録を作成します。 | より正確な文字起こしのため、Persona サーバーが録音全体をもう一度聞いています。終わるとすぐに議事録を作成します。 |
| `For this iPhone only. With it on, a meeting transcribed on the hub sends no audio over cellular data: this iPhone transcribes it meanwhile, and the audio goes to the hub once you're on Wi-Fi. An hour of meeting is about 115 MB.` | Settings › meeting transcription, Wi-Fi only toggle footer (Recording/MeetingTranscriptionViews.swift:281) | en | For this iPhone only. With it on, a meeting transcribed on the hub sends no audio over cellular data: this iPhone transcribes it meanwhile, and the audio goes to the hub once you're on Wi-Fi. An hour of meeting is about 115 MB. | For this iPhone only. With it on, a meeting transcribed on the Persona server sends no audio over cellular data: this iPhone transcribes it meanwhile, and the audio goes to the server once you're on Wi-Fi. An hour of meeting is about 115 MB. |
|  |  | zh-Hans | 只对这台 iPhone 生效。打开后，在 hub 上转写的会议不会用蜂窝数据发送音频：这期间由这台 iPhone 转写，连上 Wi-Fi 后再把音频发给 hub。一小时的会议大约 115 MB。 | 只对这台 iPhone 生效。打开后，在 Persona 服务器上转写的会议不会用蜂窝数据发送音频：这期间由这台 iPhone 转写，连上 Wi-Fi 后再把音频发给服务器。一小时的会议大约 115 MB。 |
|  |  | ja | この iPhone だけの設定です。オンにすると、ハブで文字起こしする会議はモバイルデータ通信で音声を送りません。その間はこの iPhone が文字起こしし、Wi-Fi につながったら音声をハブに送ります。1時間の会議で約 115 MB です。 | この iPhone だけの設定です。オンにすると、Persona サーバーで文字起こしする会議はモバイルデータ通信で音声を送りません。その間はこの iPhone が文字起こしし、Wi-Fi につながったら音声を Persona サーバーに送ります。1時間の会議で約 115 MB です。 |
| `Forced offline by hub admin: %@ [Web Publishing]` | Settings › Published Pages, page taken down by an admin (Views/WebPublishing/PublishedPagesView.swift:809); 'hub admin' here is a person, not the Hub admin page title | en | Forced offline by hub admin: %@ | Forced offline by the Persona server's admin: %@ |
|  |  | zh-Hans | 已被中心管理员强制下线：%@ | 已被 Persona 服务器管理员强制下线：%@ |
|  |  | ja | ハブ管理者により強制オフライン化されました：%@ | Persona サーバーの管理者により強制オフライン化されました：%@ |
| `From then on, the app connects to the hub directly only. You'll need to remove the authorized_keys line on the server yourself.` | Settings › SSH Tunnel, remove tunnel confirmation (Views/Settings/SSHTunnelView.swift:203); 'the server' there is the SSH server, made explicit | en | From then on, the app connects to the hub directly only. You'll need to remove the authorized_keys line on the server yourself. | From then on, the app connects to the Persona server directly only. You'll need to remove the authorized_keys line on the SSH server yourself. |
|  |  | zh-Hans | 之后只直连 hub。服务器上的那行 authorized_keys 需要你自己删。 | 之后只直连 Persona 服务器。SSH 服务器上的那行 authorized_keys 需要你自己删。 |
|  |  | ja | 以降はハブに直接接続するだけになります。サーバー上のauthorized_keysの行はご自身で削除してください。 | 以降は Persona サーバーに直接接続するだけになります。SSHサーバー上のauthorized_keysの行はご自身で削除してください。 |
| `Get a new code from setting up the hub, or on a connected device under Devices › Connect a new device in Settings (under Advanced › Devices & Pairing on Apple, or Advanced on Web).` | pairing sheet, expired code footer (Views/Settings/SettingsView.swift:1203) | en | Get a new code from setting up the hub, or on a connected device under Devices › Connect a new device in Settings (under Advanced › Devices & Pairing on Apple, or Advanced on Web). | Get a new code from setting up the Persona server, or on a connected device under Devices › Connect a new device in Settings (under Devices & Persona Server › Devices & Pairing on Apple, or directly in Settings on the web). |
|  |  | zh-Hans | 在 hub 装好时的屏幕上，或在已连接设备的设置里打开「设备 › 连接新设备」（Apple 设备在「高级 › 设备与配对 › 设备」，网页端在「高级 › 设备」，Android 在「设备」）再生成一个码。 | 在 Persona 服务器装好时的屏幕上，或在已连接设备的设置里打开「设备 › 连接新设备」（Apple 设备在「设备与 Persona 服务器 › 设备与配对 › 设备」，网页端在「设备」，Android 在「设备」）再生成一个码。 |
|  |  | ja | hub のセットアップ画面、または接続済みデバイスの設定で「デバイス › 新しいデバイスを接続」（Apple デバイスでは「詳細設定 › デバイスとペアリング › デバイス」、Web では「詳細 › デバイス」、Android では「デバイス」）から新しいコードを出してください。 | Persona サーバーのセットアップ画面、または接続済みデバイスの設定で「デバイス › 新しいデバイスを接続」（Apple デバイスでは「デバイスと Persona サーバー › デバイスとペアリング › デバイス」、Web では「デバイス」、Android では「デバイス」）から新しいコードを出してください。 |
| `GitHub markets: a private repo needs a read-only token (read access to this repo's Contents). A token helps a public repo too: it raises the limit from 60 reads an hour (shared by your whole network) to 5,000. Choose Public repositories with no permissions. It's stored encrypted on the hub, sent only to the market itself, and not shown again once saved. git: markets use the hub machine's SSH credentials and don't need one.` | Settings › Extensions › market token sheet footer (Views/Settings/ExtensionMarketViews.swift:833) | en | GitHub markets: a private repo needs a read-only token (read access to this repo's Contents). A token helps a public repo too: it raises the limit from 60 reads an hour (shared by your whole network) to 5,000. Choose Public repositories with no permissions. It's stored encrypted on the hub, sent only to the market itself, and not shown again once saved. git: markets use the hub machine's SSH credentials and don't need one. | GitHub markets: a private repo needs a read-only token (read access to this repo's Contents). A token helps a public repo too: it raises the limit from 60 reads an hour (shared by your whole network) to 5,000. Choose Public repositories with no permissions. It's stored encrypted on the Persona server, sent only to the market itself, and not shown again once saved. git: markets use the SSH credentials of the computer running the Persona server and don't need one. |
|  |  | zh-Hans | GitHub 市场：私有仓库要一个只读 token（这个仓库的 Contents 读权限）；公开仓库填一个也有用，读的额度从每小时 60 次（整个网络共用）提到 5000 次，选 Public repositories、不勾权限就行。加密存在 hub 上，只发给市场自己，存好后不再显示。git: 市场用 hub 机器的 SSH 凭据，不用填。 | GitHub 市场：私有仓库要一个只读 token（这个仓库的 Contents 读权限）；公开仓库填一个也有用，读的额度从每小时 60 次（整个网络共用）提到 5000 次，选 Public repositories、不勾权限就行。加密存在 Persona 服务器上，只发给市场自己，存好后不再显示。git: 市场用运行 Persona 服务器的电脑的 SSH 凭据，不用填。 |
|  |  | ja | GitHubマーケット：プライベートリポジトリには読み取り専用トークンが必要です（このリポジトリのContentsの読み取り権限）。公開リポジトリでもトークンは役立ち、読み取りの上限が1時間あたり60回（ネットワーク全体で共有）から5,000回に上がります。Public repositoriesを選び、権限は付けなくてかまいません。暗号化してハブに保存され、マーケット自身にのみ送られ、保存後は表示されません。git:マーケットはハブのマシンのSSH認証情報を使うので不要です。 | GitHubマーケット：プライベートリポジトリには読み取り専用トークンが必要です（このリポジトリのContentsの読み取り権限）。公開リポジトリでもトークンは役立ち、読み取りの上限が1時間あたり60回（ネットワーク全体で共有）から5,000回に上がります。Public repositoriesを選び、権限は付けなくてかまいません。暗号化して Persona サーバーに保存され、マーケット自身にのみ送られ、保存後は表示されません。git:マーケットは Persona サーバーを動かしているコンピューターのSSH認証情報を使うので不要です。 |
| `Give another phone, Mac or browser a one-time pairing code, without going to the hub machine.` | Settings › Devices & Pairing › Devices, connect-a-new-device footer (App/DeviceCredentials.swift:341) | en | Give another phone, Mac or browser a one-time pairing code, without going to the hub machine. | Give another phone, Mac or browser a one-time pairing code, without going to the computer running the Persona server. |
|  |  | zh-Hans | 给另一台手机、Mac 或浏览器一个一次性的配对码，不用到 hub 所在的机器上操作。 | 给另一台手机、Mac 或浏览器一个一次性的配对码，不用到运行 Persona 服务器的电脑上操作。 |
|  |  | ja | 別のスマートフォン、Mac、ブラウザにワンタイムのペアリングコードを発行します。ハブのマシンで操作する必要はありません。 | 別のスマートフォン、Mac、ブラウザにワンタイムのペアリングコードを発行します。Persona サーバーを動かしているコンピューターで操作する必要はありません。 |
| `Give the hub its own APNs key (apns.json), or install Persona from TestFlight.` | Settings › Notifications › background push health, suggested action (App/PushHealth.swift:177); keeps apns.json | en | Give the hub its own APNs key (apns.json), or install Persona from TestFlight. | Give the Persona server its own APNs key (apns.json), or install Persona from TestFlight. |
|  |  | zh-Hans | 给 hub 配上自己的 APNs key（apns.json），或者从 TestFlight 装 Persona。 | 给 Persona 服务器配上自己的 APNs key（apns.json），或者从 TestFlight 装 Persona。 |
|  |  | ja | hub に APNs キー（apns.json）を設定するか、TestFlight から Persona を入れてください。 | Persona サーバーに APNs キー（apns.json）を設定するか、TestFlight から Persona を入れてください。 |
| `Go back to Settings › Hub to pair again.` | empty state of a disconnected server's Addresses / Cloudflare Access / Local Proxy / SSH Tunnel pages (Views/Settings/HubAddressesView.swift:22 and 3 others); quotes the Settings heading | en | Go back to Settings › Hub to pair again. | Go back to Settings › Devices & Persona Server › Devices & Pairing to pair again. |
|  |  | zh-Hans | 回到 设置 › hub 重新配对。 | 回到「设置 › 设备与 Persona 服务器 › 设备与配对」重新配对。 |
|  |  | ja | 設定 › ハブに戻って再度ペアリングしてください。 | 「設定 › デバイスと Persona サーバー › デバイスとペアリング」に戻って再度ペアリングしてください。 |
| `Google sign-in isn't set up on this hub: an admin adds google.client_id to manager.json.` | Mail › add Google account, not configured banner (Views/Mail/MailViews.swift:631); keeps google.client_id / manager.json | en | Google sign-in isn't set up on this hub: an admin adds google.client_id to manager.json. | Google sign-in isn't set up on this Persona server: an admin adds google.client_id to manager.json. |
|  |  | zh-Hans | 这个 hub 还没有配置 Google 登录：需要管理员在 manager.json 里写上 google.client_id。 | 这台 Persona 服务器还没有配置 Google 登录：需要管理员在 manager.json 里写上 google.client_id。 |
|  |  | ja | このハブは Google ログインが未設定です。管理者が manager.json に google.client_id を追加します。 | この Persona サーバーは Google ログインが未設定です。管理者が manager.json に google.client_id を追加します。 |
| `Got no answer from %@ through the proxy: the proxy may not reach that address, or the hub isn't listening there.` | Settings › Local Proxy, connection test error (App/LocalProxies.swift:460) | en | Got no answer from %1$@ through the proxy: the proxy may not reach that address, or the hub isn't listening there. | Got no answer from %1$@ through the proxy: the proxy may not reach that address, or the Persona server isn't listening there. |
|  |  | zh-Hans | 经代理没有拿到 %1$@ 的应答：代理可能连不到这个地址，或者 hub 没在那里监听。 | 经代理没有拿到 %1$@ 的应答：代理可能连不到这个地址，或者 Persona 服务器没在那里监听。 |
|  |  | ja | プロキシ経由で%1$@から応答がありません。プロキシがこのアドレスに届かないか、ハブがそこで待ち受けていない可能性があります。 | プロキシ経由で%1$@から応答がありません。プロキシがこのアドレスに届かないか、Persona サーバーがそこで待ち受けていない可能性があります。 |
| `homeTerminal.hubOutdated.detail` | Terminal home space, outdated detail (App/HomeTerminal.swift:240) | en | The hub this device is connected to can't open your terminals yet. | The Persona server this device is connected to can't open your terminals yet. |
|  |  | zh-Hans | 当前连接的 hub 还不能打开你的终端。 | 当前连接的 Persona 服务器还不能打开你的终端。 |
|  |  | ja | 接続中の hub はまだターミナルを開けません。 | 接続中の Persona サーバーはまだターミナルを開けません。 |
| `homeTerminal.hubOutdated.title` | Terminal home space, outdated title (App/HomeTerminal.swift:238) | en | Update the hub to use Terminal | Update the Persona server to use Terminal |
|  |  | zh-Hans | 更新 hub 后即可使用终端 | 更新 Persona 服务器后即可使用终端 |
|  |  | ja | ターミナルを使うには hub を更新してください | ターミナルを使うには Persona サーバーを更新してください |
| `homeTerminal.reason.hubOutdated` | Terminal home space, short switcher reason (App/HomeTerminal.swift:189,221) | en | Hub needs an update | Persona server needs an update |
|  |  | zh-Hans | 需要更新 hub | 需要更新 Persona 服务器 |
|  |  | ja | hub の更新が必要です | Persona サーバーの更新が必要です |
| `How the hub reaches this device while Persona is closed, for questions and finished agents.` | Settings › Notifications › background push section footer (Views/Settings/BackgroundPushSection.swift:27) | en | How the hub reaches this device while Persona is closed, for questions and finished agents. | How the Persona server reaches this device while Persona is closed, for questions and finished agents. |
|  |  | zh-Hans | Persona 没开着时，hub 靠它把提问、Agent 做完这些通知送到这台设备。 | Persona 没开着时，Persona 服务器靠它把提问、Agent 做完这些通知送到这台设备。 |
|  |  | ja | Persona を閉じている間、hub は質問や Agent の完了をこれでこのデバイスに届けます。 | Persona を閉じている間、Persona サーバーは質問や Agent の完了をこれでこのデバイスに届けます。 |
| `HTTPS hub address` | pairing sheet, password sign-in address field placeholder (Views/Settings/SettingsView.swift:1180) | en | HTTPS hub address | Persona server address (HTTPS) |
|  |  | zh-Hans | HTTPS hub 地址 | Persona 服务器地址（HTTPS） |
|  |  | ja | HTTPS ハブアドレス | Persona サーバーのアドレス（HTTPS） |
| `Hub` | Settings home group heading and Advanced list heading (Views/Settings/SettingsView.swift:193, SettingsEntryRows.swift:161); also the watch intake widget's parameter title (Shared/WatchIntakeConfiguration.swift:6,28) | en | Hub | Persona Server |
|  |  | zh-Hans | Hub | Persona 服务器 |
|  |  | ja | Hub | Persona サーバー |
| `hub` | assistant switcher, heading over the list of servers (Views/Assistant/AssistantSwitcher.swift:377) | en | hub | Persona servers |
|  |  | zh-Hans | hub | Persona 服务器 |
|  |  | ja | hub | Persona サーバー |
| `Hub Address` | Settings › Local Proxy, section heading (Views/Settings/LocalProxyView.swift:100) | en | Hub Address | Persona Server Address |
|  |  | zh-Hans | hub 地址 | Persona 服务器地址 |
|  |  | ja | ハブのアドレス | Persona サーバーのアドレス |
| `Hub confirmed` | Agent chat closeout card, claim confirmed (Views/Chat/CloseoutCard.swift:312); web says the same | en | Hub confirmed | Persona server confirmed |
|  |  | zh-Hans | hub 已核实 | Persona 服务器已核实 |
|  |  | ja | ハブが確認済み | Persona サーバーが確認済み |
| `Hub Connection` | Settings row and page title for the paired-servers page (Views/Settings/SettingsNavigation.swift:148, HubsView.swift:41) | en | Hub Connection | Persona Server Connection |
|  |  | zh-Hans | Hub 连接 | Persona 服务器连接 |
|  |  | ja | Hub 接続 | Persona サーバー接続 |
| `Hub found it deployed` | Agent chat closeout card, finding (Views/Chat/CloseoutCard.swift:285); web says the same | en | Hub found it deployed | Persona server found it deployed |
|  |  | zh-Hans | hub 查到已部署 | Persona 服务器查到已部署 |
|  |  | ja | ハブの確認ではデプロイ済み | Persona サーバーの確認ではデプロイ済み |
| `Hub found it isn't deployed` | Agent chat closeout card, finding (Views/Chat/CloseoutCard.swift:286); web says the same | en | Hub found it isn't deployed | Persona server found it isn't deployed |
|  |  | zh-Hans | hub 查到没有部署 | Persona 服务器查到没有部署 |
|  |  | ja | ハブの確認では未デプロイ | Persona サーバーの確認では未デプロイ |
| `Hub found it isn't merged` | Agent chat closeout card, finding (Views/Chat/CloseoutCard.swift:284); web says the same | en | Hub found it isn't merged | Persona server found it isn't merged |
|  |  | zh-Hans | hub 查到没有合并 | Persona 服务器查到没有合并 |
|  |  | ja | ハブの確認では未マージ | Persona サーバーの確認では未マージ |
| `Hub found it merged` | Agent chat closeout card, finding (Views/Chat/CloseoutCard.swift:283); web says the same | en | Hub found it merged | Persona server found it merged |
|  |  | zh-Hans | hub 查到已合并 | Persona 服务器查到已合并 |
|  |  | ja | ハブの確認ではマージ済み | Persona サーバーの確認ではマージ済み |
| `Hub Machine` | Settings › model launchers, test result heading for the server's own computer (Views/Settings/ModelLaunchersView.swift:983); one line, may truncate | en | Hub Machine | Computer Running the Persona Server |
|  |  | zh-Hans | hub 所在的机器 | 运行 Persona 服务器的电脑 |
|  |  | ja | ハブのマシン | Persona サーバーを動かしているコンピューター |
| `Hub navigation` | template part for the web sidebar's arrangement (Views/AgentConsole/NativeTemplates.swift:199) | en | Hub navigation | Web sidebar |
|  |  | zh-Hans | hub 导航 | 网页侧栏 |
|  |  | ja | ハブのナビゲーション | Web のサイドバー |
| `Hub Only` | Settings › model provider › where it runs option, next to All Computers / Selected Computers (Views/Settings/ProviderScopeForm.swift:21) | en | Hub Only | Persona Server Only |
|  |  | zh-Hans | 只在 hub | 只在 Persona 服务器 |
|  |  | ja | ハブのみ | Persona サーバーのみ |
| `Hub only` | Settings › model provider, where-it-runs summary (Views/Settings/ProviderScopeForm.swift:184) | en | Hub only | Persona server only |
|  |  | zh-Hans | 只留在 hub | 只留在 Persona 服务器 |
|  |  | ja | ハブのみ | Persona サーバーのみ |
| `Hub Transcription on Wi-Fi Only` | Settings › meeting transcription, toggle (Recording/MeetingTranscriptionViews.swift:277) | en | Hub Transcription on Wi-Fi Only | Persona Server Transcription on Wi-Fi Only |
|  |  | zh-Hans | 仅在 Wi-Fi 下用 hub 转写 | 仅在 Wi-Fi 下用 Persona 服务器转写 |
|  |  | ja | ハブでの文字起こしは Wi-Fi のみ | Persona サーバーでの文字起こしは Wi-Fi のみ |
| `Hub update available: %@` | Settings › Hub Version row / update page status (Views/Settings/HubUpdateViews.swift:839) | en | Hub update available: %1$@ | Persona server update available: %1$@ |
|  |  | zh-Hans | hub 有新版本 %1$@ | Persona 服务器有新版本 %1$@ |
|  |  | ja | ハブの新しいバージョン%1$@があります | Persona サーバーの新しいバージョン%1$@があります |
| `Hub update needed` | Inbox › Lark, notice title (Views/Inbox/Lark/LarkConversationsView.swift:927) | en | Hub update needed | Persona server update needed |
|  |  | zh-Hans | 需要更新 Hub | 需要更新 Persona 服务器 |
|  |  | ja | ハブのアップデートが必要です | Persona サーバーのアップデートが必要です |
| `Hub updating: %@` | Settings › Hub Version row / update page status (Views/Settings/HubUpdateViews.swift:836) | en | Hub updating: %1$@ | Persona server updating: %1$@ |
|  |  | zh-Hans | hub 正在更新：%1$@ | Persona 服务器正在更新：%1$@ |
|  |  | ja | ハブを更新中：%1$@ | Persona サーバーを更新中：%1$@ |
| `Hub updating…` | connection title while the server restarts into a new version (Views/ConnectionTitle.swift:62) | en | Hub updating… | Persona server updating… |
|  |  | zh-Hans | hub 正在更新… | Persona 服务器正在更新… |
|  |  | ja | ハブを更新中… | Persona サーバーを更新中… |
| `Hub uses a private network address [Sharing Site]` | Settings › Sharing links, private address warning (Views/Settings/SharingSiteSettingsView.swift:220) | en | Hub uses a private network address | The Persona server uses a private network address |
|  |  | zh-Hans | Hub 当前使用的是内网地址 | Persona 服务器当前使用的是内网地址 |
|  |  | ja | ハブはプライベートネットワークアドレスを使用しています | Persona サーバーはプライベートネットワークアドレスを使用しています |
| `Hub Version` | Settings row that opens the update page (Views/Settings/SettingsNavigation.swift:150) | en | Hub Version | Persona Server Version |
|  |  | zh-Hans | Hub 版本 | Persona 服务器版本 |
|  |  | ja | ハブのバージョン | Persona サーバーのバージョン |
| `If this device can't reach the hub's address (different network, no VPN), you can go through an SSH server that can reach the hub.` | pairing sheet, SSH tunnel section footer (Views/Settings/SettingsView.swift:1327) | en | If this device can't reach the hub's address (different network, no VPN), you can go through an SSH server that can reach the hub. | If this device can't reach the Persona server's address (different network, no VPN), you can go through an SSH server that can reach the Persona server. |
|  |  | zh-Hans | 这台设备访问不到 hub 的地址时（不在同一个网络、没开 VPN），可以经一台能访问 hub 的 SSH 服务器转过去。 | 这台设备访问不到 Persona 服务器的地址时（不在同一个网络、没开 VPN），可以经一台能访问 Persona 服务器的 SSH 服务器转过去。 |
|  |  | ja | このデバイスからハブのアドレスに届かない場合（別のネットワーク、VPN未接続など）は、ハブにアクセスできるSSHサーバーを経由できます。 | このデバイスから Persona サーバーのアドレスに届かない場合（別のネットワーク、VPN未接続など）は、Persona サーバーにアクセスできるSSHサーバーを経由できます。 |
| `If you use the terminal on the hub's machine: run this line there and it prints a QR code and a pairing link.` | pairing sheet, command line section footer under 'personad hub pair' (Views/Settings/SettingsView.swift:1336) | en | If you use the terminal on the hub's machine: run this line there and it prints a QR code and a pairing link. | If you use the terminal on the computer running the Persona server: run this line there and it prints a QR code and a pairing link. |
|  |  | zh-Hans | 会用 hub 所在机器的终端的话：在那台机器上运行这一行，它会打印二维码和配对链接。 | 会用运行 Persona 服务器的电脑的终端的话：在那台电脑上运行这一行，它会打印二维码和配对链接。 |
|  |  | ja | hub のマシンでターミナルを使う場合：そのマシンでこの行を実行すると、QR コードとペアリングリンクが表示されます。 | Persona サーバーを動かしているコンピューターでターミナルを使う場合：そのコンピューターでこの行を実行すると、QR コードとペアリングリンクが表示されます。 |
| `Images download again from the hub when you see them.` | Settings › Storage, chat images row (Views/Settings/StorageView.swift:40) | en | Images download again from the hub when you see them. | Images download again from the Persona server when you see them. |
|  |  | zh-Hans | 图片显示时会重新从中枢下载。 | 图片显示时会重新从 Persona 服务器下载。 |
|  |  | ja | 画像は表示するときにハブから再度ダウンロードします。 | 画像は表示するときに Persona サーバーから再度ダウンロードします。 |
| `Install and turn on an extension that provides a tunnel on the hub, then come back here.` | Settings › in-app tunnel, no tunnel extension (Views/Settings/InAppTunnelView.swift:30) | en | Install and turn on an extension that provides a tunnel on the hub, then come back here. | Install and turn on an extension that provides a tunnel on the Persona server, then come back here. |
|  |  | zh-Hans | 在 hub 上装好并打开提供内网隧道的扩展，再回到这里。 | 在 Persona 服务器上装好并打开提供内网隧道的扩展，再回到这里。 |
|  |  | ja | hub でトンネルを提供する拡張機能をインストールしてオンにしてから、ここに戻ってください。 | Persona サーバーでトンネルを提供する拡張機能をインストールしてオンにしてから、ここに戻ってください。 |
| `Install on hub` | Settings › Extensions, install progress step (Views/Settings/ExtensionOperations.swift:352) | en | Install on hub | Install on the Persona server |
|  |  | zh-Hans | 装进 hub | 装进 Persona 服务器 |
|  |  | ja | hubにインストール | Persona サーバーにインストール |
| `Installing the hub's Persona build on this computer…` | Computers list, installing Persona on a computer (Views/Machines/MachinesView.swift:723) | en | Installing the hub's Persona build on this computer… | Installing the same version of Persona as the Persona server on this computer… |
|  |  | zh-Hans | 正在把 hub 这一版的 Persona 装到这台电脑… | 正在把和 Persona 服务器同一版本的 Persona 装到这台电脑… |
|  |  | ja | ハブと同じバージョンのPersonaをこのコンピューターにインストールしています… | Persona サーバーと同じバージョンの Persona をこのコンピューターにインストールしています… |
| `Invalid hub address` | pairing sheet, password sign-in error (Shared/PasswordLogin.swift:19) | en | Invalid hub address | Invalid Persona server address |
|  |  | zh-Hans | hub 地址无效 | Persona 服务器地址无效 |
|  |  | ja | ハブアドレスが無効です | Persona サーバーのアドレスが無効です |
| `iPhone does not apply the hub sidebar arrangement. The three native tabs are applied instead.` | template preview in the Agent console, unsupported part note (Views/AgentConsole/NativeTemplates.swift:200) | en | iPhone does not apply the hub sidebar arrangement. The three native tabs are applied instead. | iPhone does not apply the web sidebar's arrangement. It uses the three native tabs instead. |
|  |  | zh-Hans | 这台 iPhone 会使用三个原生标签页。hub 的侧边栏布局不适用于此设备。 | 这台 iPhone 不使用网页侧栏的排列，改用三个原生标签页。 |
|  |  | ja | このiPhoneでは、標準の3つのタブが使われます。ハブのサイドバーの配置は適用されません。 | この iPhone では Web のサイドバーの配置は使わず、標準の3つのタブを使います。 |
| `It is deleted from the hub and from your other devices. Where it is in use, the default avatar comes back.` | Settings › Avatar, delete uploaded avatar confirmation (Views/Settings/PersonaSettingsView.swift:57) | en | It is deleted from the hub and from your other devices. Where it is in use, the default avatar comes back. | It is deleted from the Persona server and from your other devices. Where it is in use, the default avatar comes back. |
|  |  | zh-Hans | 会从 hub 和你的其他设备上删除。正在用它的地方会换回默认形象。 | 会从 Persona 服务器和你的其他设备上删除。正在用它的地方会换回默认形象。 |
|  |  | ja | ハブとほかのデバイスから削除されます。使用中の場所ではデフォルトのアバターに戻ります。 | Persona サーバーとほかのデバイスから削除されます。使用中の場所ではデフォルトのアバターに戻ります。 |
| `It may not have been sent: once connected to the hub, check before deciding whether to send it again` | Inbox connector thread, send status unknown (Views/Inbox/ConnectorThread/ConnectorThreadModels.swift:384) | en | It may not have been sent: once connected to the hub, check before deciding whether to send it again | It may not have been sent: once connected to the Persona server, check before deciding whether to send it again |
|  |  | zh-Hans | 可能没发出去：连上 hub 后看一眼再决定要不要重发 | 可能没发出去：连上 Persona 服务器后看一眼再决定要不要重发 |
|  |  | ja | 送信されていない可能性があります：hub に接続してから確認し、再送するか決めてください | 送信されていない可能性があります：Persona サーバーに接続してから確認し、再送するか決めてください |
| `It records the whole day, and your hub writes a recap of it every evening.` | all-day recording consent screen (Recording/RecordingDayConsentView.swift:102) | en | It records the whole day, and your hub writes a recap of it every evening. | It records the whole day, and your Persona server writes a recap of it every evening. |
|  |  | zh-Hans | 它会录下一整天，hub 每晚据此写出当日回顾。 | 它会录下一整天，Persona 服务器每晚据此写出当日回顾。 |
|  |  | ja | 1日中録音し、ハブが毎晩その日のまとめを作成します。 | 1日中録音し、Persona サーバーが毎晩その日のまとめを作成します。 |
| `It's no longer in the hub's configuration.` | computer detail, 'Can't find this machine' empty state (Views/Machines/MachineDetailView.swift:157); ja このマシン → このコンピューター | en | It's no longer in the hub's configuration. | It's no longer in the Persona server's configuration. |
|  |  | zh-Hans | hub 的配置里已经没有它了。 | Persona 服务器的配置里已经没有它了。 |
|  |  | ja | ハブの設定にこのマシンはもうありません。 | Persona サーバーの設定にこのコンピューターはもうありません。 |
| `It's written once the day's text reaches the hub.` | all-day recording, recap waiting (Recording/RecordingDayView.swift:258) | en | It's written once the day's text reaches the hub. | It's written once the day's text reaches the Persona server. |
|  |  | zh-Hans | 当天的文字传到 hub 后就会写。 | 当天的文字传到 Persona 服务器后就会写。 |
|  |  | ja | その日のテキストがハブに届くと作成されます。 | その日のテキストが Persona サーバーに届くと作成されます。 |
| `Keys are stored encrypted on the hub and only handed to the computer at launch. They're never written to a file.` | Settings › model launchers, keys footer (Views/Settings/ModelLaunchersView.swift:229) | en | Keys are stored encrypted on the hub and only handed to the computer at launch. They're never written to a file. | Keys are stored encrypted on the Persona server and only handed to the computer at launch. They're never written to a file. |
|  |  | zh-Hans | Key 加密存在 hub，启动时才交给那台电脑，不写进文件。 | Key 加密存在 Persona 服务器，启动时才交给那台电脑，不写进文件。 |
|  |  | ja | Keyは暗号化されてハブに保存され、起動時にのみそのコンピューターへ渡されます。ファイルには書き込まれません。 | Keyは暗号化されて Persona サーバーに保存され、起動時にのみそのコンピューターへ渡されます。ファイルには書き込まれません。 |
| `Knowledge is read-only on the hub, so Persona can't answer now.` | meeting Ask, knowledge read-only error (Recording/MeetingAsk.swift:266) | en | Knowledge is read-only on the hub, so Persona can't answer now. | Knowledge is read-only on the Persona server, so Persona can't answer now. |
|  |  | zh-Hans | hub 上的知识库是只读的，Persona 现在没法回答。 | Persona 服务器上的知识库是只读的，Persona 现在没法回答。 |
|  |  | ja | hub のナレッジが読み取り専用のため、Persona は今答えられません。 | Persona サーバーのナレッジが読み取り専用のため、Persona は今答えられません。 |
| `Knowledge is read-only on the hub, so this can't change now.` | meeting conversation / photos, knowledge read-only error (Recording/MeetingConversation.swift:539, MeetingPhotos.swift:496) | en | Knowledge is read-only on the hub, so this can't change now. | Knowledge is read-only on the Persona server, so this can't change now. |
|  |  | zh-Hans | hub 上的知识库是只读的，现在改不了。 | Persona 服务器上的知识库是只读的，现在改不了。 |
|  |  | ja | ハブのナレッジが読み取り専用のため、今は変更できません。 | Persona サーバーのナレッジが読み取り専用のため、今は変更できません。 |
| `Lark is turned off on the hub machine, so the Lark bot can't be set up or changed here. Everything you already have stays.` | Settings › Lark bot, module off notice (App/LarkModule.swift:56); a module switch, so 'on the Persona server' like the web's module-off strings | en | Lark is turned off on the hub machine, so the Lark bot can't be set up or changed here. Everything you already have stays. | Lark is turned off on the Persona server, so the Lark bot can't be set up or changed here. Everything you already have stays. |
|  |  | zh-Hans | hub 所在的机器上关闭了飞书，所以这里不能设置或更改飞书机器人。已有的内容都会保留。 | Persona 服务器上关闭了飞书，所以这里不能设置或更改飞书机器人。已有的内容都会保留。 |
|  |  | ja | ハブのマシンでLarkがオフのため、ここではLarkボットの設定や変更はできません。すでにある内容はそのまま残ります。 | Persona サーバーでLarkがオフのため、ここではLarkボットの設定や変更はできません。すでにある内容はそのまま残ります。 |
| `Lark sign-in expired: sign in to the Lark gateway again on the hub machine` | Lark chat, sign-in expired (Views/Inbox/Lark/LarkChatStates.swift:31); a physical sign-in, so the computer | en | Lark sign-in expired: sign in to the Lark gateway again on the hub machine | Lark sign-in expired: sign in to the Lark gateway again on the computer running the Persona server |
|  |  | zh-Hans | 飞书登录已失效：在 hub 所在的机器上重新登录飞书网关 | 飞书登录已失效：在运行 Persona 服务器的电脑上重新登录飞书网关 |
|  |  | ja | Larkのログインが無効になりました。ハブのマシンでLarkゲートウェイに再ログインしてください | Larkのログインが無効になりました。Persona サーバーを動かしているコンピューターでLarkゲートウェイに再ログインしてください |
| `Latest channel routing loaded from the hub. [Integrations Conflict]` | Integrations editor, conflict reload notice (Features/Integrations/IntegrationEditorSheet.swift:284) | en | Latest channel routing loaded from the hub. | Latest channel routing loaded from the Persona server. |
|  |  | zh-Hans | 已从 Hub 读取最新渠道路由。 | 已从 Persona 服务器读取最新渠道路由。 |
|  |  | ja | ハブから最新のチャネルルーティングを読み込みました。 | Persona サーバーから最新のチャネルルーティングを読み込みました。 |
| `Latest configuration loaded from the hub. [Integrations Conflict]` | Integrations editor, conflict reload notice (Features/Integrations/IntegrationEditorSheet.swift:279) | en | Latest configuration loaded from the hub. | Latest configuration loaded from the Persona server. |
|  |  | zh-Hans | 已从 Hub 读取最新配置。 | 已从 Persona 服务器读取最新配置。 |
|  |  | ja | ハブから最新の設定を読み込みました。 | Persona サーバーから最新の設定を読み込みました。 |
| `Lists and Lark chats load again from the hub.` | Settings › Storage, page state row (Views/Settings/StorageView.swift:42) | en | Lists and Lark chats load again from the hub. | Lists and Lark chats load again from the Persona server. |
|  |  | zh-Hans | 列表和飞书会话会重新从中枢加载。 | 列表和飞书会话会重新从 Persona 服务器加载。 |
|  |  | ja | リストとLarkのチャットはハブから再度読み込みます。 | リストとLarkのチャットは Persona サーバーから再度読み込みます。 |
| `Mail is turned off on the hub machine, so accounts can't be added or changed here. Mail already in your Inbox stays.` | Settings › Mail, module off notice (App/MailModule.swift:56); module switch, 'on the Persona server' like the web | en | Mail is turned off on the hub machine, so accounts can't be added or changed here. Mail already in your Inbox stays. | Mail is turned off on the Persona server, so accounts can't be added or changed here. Mail already in your Inbox stays. |
|  |  | zh-Hans | hub 所在的机器上已关闭邮件功能，所以这里不能添加或更改邮箱账号。收件箱里已有的邮件会保留。 | Persona 服务器上已关闭邮件功能，所以这里不能添加或更改邮箱账号。收件箱里已有的邮件会保留。 |
|  |  | ja | ハブのマシンでメール機能がオフになっているため、ここではアカウントの追加や変更はできません。受信トレイにあるメールはそのまま残ります。 | Persona サーバーでメール機能がオフになっているため、ここではアカウントの追加や変更はできません。受信トレイにあるメールはそのまま残ります。 |
| `Mail is turned off on the hub machine, so the full message and its attachments can't be loaded. No text was saved for this mail.` | Mail, stored message when mail is off (Views/Mail/MailStoredView.swift:104); module switch, 'on the Persona server' like the web's mail_off_stored | en | Mail is turned off on the hub machine, so the full message and its attachments can't be loaded. No text was saved for this mail. | Mail is turned off on the Persona server, so the full message and its attachments can't be loaded. No text was saved for this mail. |
|  |  | zh-Hans | hub 所在的机器上已关闭邮件功能，无法加载完整邮件和附件。这封邮件没有保存下来的文字。 | Persona 服务器上已关闭邮件功能，无法加载完整邮件和附件。这封邮件没有保存下来的文字。 |
|  |  | ja | ハブのマシンでメール機能がオフになっているため、メールの全文と添付ファイルは読み込めません。このメールのテキストは保存されていません。 | Persona サーバーでメール機能がオフになっているため、メールの全文と添付ファイルは読み込めません。このメールのテキストは保存されていません。 |
| `Mail is turned off on the hub machine, so the full message and its attachments can't be loaded. This is the text saved earlier, and it is cut short.` | Mail, stored message when mail is off (Views/Mail/MailStoredView.swift:120); module switch, 'on the Persona server' like the web's mail_off_stored | en | Mail is turned off on the hub machine, so the full message and its attachments can't be loaded. This is the text saved earlier, and it is cut short. | Mail is turned off on the Persona server, so the full message and its attachments can't be loaded. This is the text saved earlier, and it is cut short. |
|  |  | zh-Hans | hub 所在的机器上已关闭邮件功能，无法加载完整邮件和附件。这里是之前保存的文字，内容不完整。 | Persona 服务器上已关闭邮件功能，无法加载完整邮件和附件。这里是之前保存的文字，内容不完整。 |
|  |  | ja | ハブのマシンでメール機能がオフになっているため、メールの全文と添付ファイルは読み込めません。以前に保存されたテキストを表示しています。このテキストは途中までです。 | Persona サーバーでメール機能がオフになっているため、メールの全文と添付ファイルは読み込めません。以前に保存されたテキストを表示しています。このテキストは途中までです。 |
| `Mail is turned off on the hub machine, so the full message and its attachments can't be loaded. This is the text saved earlier.` | Mail, stored message when mail is off (Views/Mail/MailStoredView.swift:121); module switch, 'on the Persona server' like the web's mail_off_stored | en | Mail is turned off on the hub machine, so the full message and its attachments can't be loaded. This is the text saved earlier. | Mail is turned off on the Persona server, so the full message and its attachments can't be loaded. This is the text saved earlier. |
|  |  | zh-Hans | hub 所在的机器上已关闭邮件功能，无法加载完整邮件和附件。这里是之前保存的文字。 | Persona 服务器上已关闭邮件功能，无法加载完整邮件和附件。这里是之前保存的文字。 |
|  |  | ja | ハブのマシンでメール機能がオフになっているため、メールの全文と添付ファイルは読み込めません。以前に保存されたテキストを表示しています。 | Persona サーバーでメール機能がオフになっているため、メールの全文と添付ファイルは読み込めません。以前に保存されたテキストを表示しています。 |
| `Mail is turned off on the hub machine, so the full message and its attachments can't be loaded. This is the text saved earlier; a long message may be cut short.` | Mail, stored message when mail is off (Views/Mail/MailStoredView.swift:122); module switch, 'on the Persona server' like the web's mail_off_stored | en | Mail is turned off on the hub machine, so the full message and its attachments can't be loaded. This is the text saved earlier; a long message may be cut short. | Mail is turned off on the Persona server, so the full message and its attachments can't be loaded. This is the text saved earlier; a long message may be cut short. |
|  |  | zh-Hans | hub 所在的机器上已关闭邮件功能，无法加载完整邮件和附件。这里是之前保存的文字，较长的邮件可能不完整。 | Persona 服务器上已关闭邮件功能，无法加载完整邮件和附件。这里是之前保存的文字，较长的邮件可能不完整。 |
|  |  | ja | ハブのマシンでメール機能がオフになっているため、メールの全文と添付ファイルは読み込めません。以前に保存されたテキストを表示しています。長いメールは途中までの場合があります。 | Persona サーバーでメール機能がオフになっているため、メールの全文と添付ファイルは読み込めません。以前に保存されたテキストを表示しています。長いメールは途中までの場合があります。 |
| `Make Current Hub` | Settings › Hub Connection page, make a group current (Views/Settings/HubsView.swift:156) | en | Make Current Hub | Make Current Server |
|  |  | zh-Hans | 设为当前 hub | 设为当前服务器 |
|  |  | ja | 現在のハブにする | 現在のサーバーにする |
| `Meeting recording is off on this hub, so new minutes aren't written. What's already here stays.` | meeting minutes and Apple Watch meeting view, recording off (Recording/RecordingMinutesView.swift:552, PersonaWatch/WatchMeetingViews.swift:107) | en | Meeting recording is off on this hub, so new minutes aren't written. What's already here stays. | Meeting recording is off on this Persona server, so new minutes aren't written. What's already here stays. |
|  |  | zh-Hans | 这台 hub 关闭了会议录音，不会再整理新的纪要。已有的内容都还在。 | 这台 Persona 服务器关闭了会议录音，不会再整理新的纪要。已有的内容都还在。 |
|  |  | ja | このhubでは会議の録音がオフのため、新しい議事録は作成されません。すでにある内容はそのまま残ります。 | この Persona サーバーでは会議の録音がオフのため、新しい議事録は作成されません。すでにある内容はそのまま残ります。 |
| `Meeting recording is off on this hub.` | recording start refusal and Apple Watch all-day view (Recording/MeetingRecorder.swift:148, PersonaWatch/WatchAllDayView.swift:232) | en | Meeting recording is off on this hub. | Meeting recording is off on this Persona server. |
|  |  | zh-Hans | 这台 hub 关闭了会议录音。 | 这台 Persona 服务器关闭了会议录音。 |
|  |  | ja | このhubでは会議の録音がオフです。 | Persona サーバーでは会議の録音がオフです。 |
| `Meeting recording is off on this hub. The recordings you already have stay here to read or delete.` | Recordings section, recording off (Recording/RecordingsSection.swift:79) | en | Meeting recording is off on this hub. The recordings you already have stay here to read or delete. | Meeting recording is off on this Persona server. The recordings you already have stay here to read or delete. |
|  |  | zh-Hans | 这台 hub 关闭了会议录音。已有的录音都还在这里，可以查看，也可以删除。 | 这台 Persona 服务器关闭了会议录音。已有的录音都还在这里，可以查看，也可以删除。 |
|  |  | ja | このhubでは会議の録音がオフです。すでにある録音はここに残り、読むことも削除することもできます。 | この Persona サーバーでは会議の録音がオフです。すでにある録音はここに残り、読むことも削除することもできます。 |
| `Messages here are just for you: they aren't stored on the hub or handed to AI, and viewing them doesn't mark them as read. Persona is read-only and never sends messages for you.` | Messages page, privacy footer (Views/Messages/MessagesViews.swift:88) | en | Messages here are just for you: they aren't stored on the hub or handed to AI, and viewing them doesn't mark them as read. Persona is read-only and never sends messages for you. | Messages here are just for you: they aren't stored on the Persona server or handed to AI, and viewing them doesn't mark them as read. Persona is read-only and never sends messages for you. |
|  |  | zh-Hans | 消息只在这里给你自己看：不存到 hub、不交给 AI，看了也不会标成已读。Persona 只读，不会替你发消息。 | 消息只在这里给你自己看：不存到 Persona 服务器、不交给 AI，看了也不会标成已读。Persona 只读，不会替你发消息。 |
|  |  | ja | ここのメッセージはあなただけが見られます。ハブには保存されず、AIにも渡されず、見ても既読になりません。Personaは読み取り専用で、代わりにメッセージを送ることはありません。 | ここのメッセージはあなただけが見られます。Persona サーバーには保存されず、AIにも渡されず、見ても既読になりません。Personaは読み取り専用で、代わりにメッセージを送ることはありません。 |
| `Minutes are written once the text reaches the hub.` | meeting minutes, waiting for text (Recording/RecordingMinutesView.swift:354) | en | Minutes are written once the text reaches the hub. | Minutes are written once the text reaches the Persona server. |
|  |  | zh-Hans | 转写文字同步到 hub 后会整理纪要。 | 转写文字同步到 Persona 服务器后会整理纪要。 |
|  |  | ja | 文字起こしがhubに届くと議事録を作成します。 | 文字起こしが Persona サーバーに届くと議事録を作成します。 |
| `Names and words the hub's transcription should spell right, such as people, products and projects: up to 200, each at most 40 characters. A meeting's title and its attendees are added by themselves.` | Settings › meeting transcription, glossary footer (Recording/MeetingTranscriptionViews.swift:318) | en | Names and words the hub's transcription should spell right, such as people, products and projects: up to 200, each at most 40 characters. A meeting's title and its attendees are added by themselves. | Names and words the Persona server's transcription should spell right, such as people, products and projects: up to 200, each at most 40 characters. A meeting's title and its attendees are added by themselves. |
|  |  | zh-Hans | 希望 hub 转写时写对的名字和词语，比如人名、产品和项目：最多 200 个，每个不超过 40 个字。会议标题和参会人会自动加上。 | 希望 Persona 服务器转写时写对的名字和词语，比如人名、产品和项目：最多 200 个，每个不超过 40 个字。会议标题和参会人会自动加上。 |
|  |  | ja | ハブの文字起こしで正しく書いてほしい名前や語句（人名、製品、プロジェクトなど）。最大 200 件、各 40 文字まで。会議のタイトルと参加者は自動で加わります。 | Persona サーバーの文字起こしで正しく書いてほしい名前や語句（人名、製品、プロジェクトなど）。最大 200 件、各 40 文字まで。会議のタイトルと参加者は自動で加わります。 |
| `New hub image: %@` | Settings › Hub Version row / update page status for Docker (Views/Settings/HubUpdateViews.swift:840) | en | New hub image: %1$@ | New Persona server image: %1$@ |
|  |  | zh-Hans | hub 有新镜像 %1$@ | Persona 服务器有新镜像 %1$@ |
|  |  | ja | ハブの新しいイメージ%1$@があります | Persona サーバーの新しいイメージ%1$@があります |
| `No audio on the hub for %@. This iPhone's text fills in there.` | meeting transcription facts, audio gaps (Recording/MeetingTranscriptionViews.swift:180) | en | No audio on the hub for %1$@. This iPhone's text fills in there. | No audio on the Persona server for %1$@. This iPhone's text fills in there. |
|  |  | zh-Hans | hub 缺少 %1$@ 的音频，这些地方用这台 iPhone 的文字补上。 | Persona 服务器缺少 %1$@ 的音频，这些地方用这台 iPhone 的文字补上。 |
|  |  | ja | ハブには %1$@ の音声がありません。その部分はこの iPhone のテキストで補います。 | Persona サーバーには %1$@ の音声がありません。その部分はこの iPhone のテキストで補います。 |
| `No computer gets the key. It stays on the hub, which still uses it for direct API calls like triage and translation.` | Settings › model provider › Computers page, Persona Server Only footer (Views/Settings/ProviderComputersPage.swift:87) | en | No computer gets the key. It stays on the hub, which still uses it for direct API calls like triage and translation. | No computer gets the key. It stays on the Persona server, which still uses it for direct API calls like triage and translation. |
|  |  | zh-Hans | Key 不发给任何电脑，只留在 hub；hub 仍用它直接调 API，比如分诊和翻译。 | Key 不发给任何电脑，只留在 Persona 服务器；服务器仍用它直接调 API，比如分诊和翻译。 |
|  |  | ja | キーはどのコンピューターにも渡さず、ハブに残ります。ハブは振り分けや翻訳などの直接 API 呼び出しに引き続き使います。 | キーはどのコンピューターにも渡さず、Persona サーバーに残ります。Persona サーバーは振り分けや翻訳などの直接 API 呼び出しに引き続き使います。 |
| `No computers are connected to the hub yet.` | Settings › model provider › Computers page, empty list (Views/Settings/ProviderComputersPage.swift:100) | en | No computers are connected to the hub yet. | No computers are connected to the Persona server yet. |
|  |  | zh-Hans | 还没有电脑连到 hub。 | 还没有电脑连到 Persona 服务器。 |
|  |  | ja | ハブにつながっているコンピューターはまだありません。 | Persona サーバーにつながっているコンピューターはまだありません。 |
| `No Hub Connected [Integrations]` | Integrations page, not connected title (Features/Integrations/IntegrationsView.swift:52) | en | No Hub Connected | No Persona Server Connected |
|  |  | zh-Hans | 尚未连接 Hub | 尚未连接 Persona 服务器 |
|  |  | ja | ハブ未接続 | Persona サーバー未接続 |
| `No hub needed — explore every feature with sample data` | welcome screen, under Explore demo (Views/Settings/SettingsView.swift:1042) | en | No hub needed — explore every feature with sample data | No Persona server needed — explore every feature with sample data |
|  |  | zh-Hans | 无需 hub，用示例数据体验全部功能 | 无需 Persona 服务器，用示例数据体验全部功能 |
|  |  | ja | ハブ不要。サンプルデータですべての機能を体験できます | Persona サーバー不要。サンプルデータですべての機能を体験できます |
| `No hub paired yet: pair one in Persona first` | share extension error, not paired (Shared/ShareTargets.swift:191) | en | No hub paired yet: pair one in Persona first | No Persona server paired yet: pair one in Persona first |
|  |  | zh-Hans | 还没有配对 hub：先在 Persona 里配对 | 还没有配对 Persona 服务器：先在 Persona 里配对 |
|  |  | ja | hub がまだペアリングされていません。先に Persona でペアリングしてください | Persona サーバーがまだペアリングされていません。先に Persona でペアリングしてください |
| `No hub yet?` | welcome screen Help alert button (Settings/SettingsView.swift:1061) | en | No hub yet? | No Persona server yet? |
|  |  | zh-Hans | 还没有 hub？ | 还没有 Persona 服务器？ |
|  |  | ja | まだ hub がありませんか？ | まだ Persona サーバーがありませんか？ |
| `No paired hub has an in-app tunnel to reach the SSH server through` | in-app tunnel error, SSH tunnel settings (App/SSHTunnels.swift:303) | en | No paired hub has an in-app tunnel to reach the SSH server through | No paired Persona server has an in-app tunnel to reach the SSH server through |
|  |  | zh-Hans | 没有哪台已配对的 hub 带内网隧道，没法经它连 SSH 服务器 | 没有哪台已配对的 Persona 服务器带内网隧道，没法经它连 SSH 服务器 |
|  |  | ja | ペアリング済みのハブにトンネルがないため、SSHサーバーに接続できません | ペアリング済みの Persona サーバーにトンネルがないため、SSHサーバーに接続できません |
| `No voice extension is running on the hub yet. Set up the duplex voice entry on the hub first` | CarPlay voice screen note (Modules/Voice/CarPlay/CarPlayVoiceSession.swift:11) | en | No voice extension is running on the hub yet. Set up the duplex voice entry on the hub first | No voice extension is running on the Persona server yet. Set up the duplex voice entry on the Persona server first |
|  |  | zh-Hans | hub 上还没有在运行的语音扩展，先在 hub 配好双工语音入口 | Persona 服务器上还没有在运行的语音扩展，先在 Persona 服务器配好双工语音入口 |
|  |  | ja | ハブで動作中の音声拡張機能がまだありません。先にハブで双方向音声の入口を設定してください | Persona サーバーで動作中の音声拡張機能がまだありません。先に Persona サーバーで双方向音声の入口を設定してください |
| `None (the hub is too old, or hasn't been told)` | hidden Dynamic Island diagnostics screen, "Stored on Hub" row value (Settings/IslandDiagnosticsView.swift:111) | en | None (the hub is too old, or hasn't been told) | None (the Persona server is too old, or hasn't been told) |
|  |  | zh-Hans | 没有（hub 太旧，或还没告诉它） | 没有（Persona 服务器太旧，或还没告诉它） |
|  |  | ja | なし（ハブが古いか、まだ伝えていません） | なし（Persona サーバーが古いか、まだ伝えていません） |
| `Not available on this hub` | toast when moving a chat between places, and extension state in Settings › Extensions (App/DirectionFilings.swift:345, Settings/ExtensionsModel.swift:585) | en | Not available on this hub | Not available on this Persona server |
|  |  | zh-Hans | 这台 hub 用不了 | 这台 Persona 服务器用不了 |
|  |  | ja | このハブでは使えません | この Persona サーバーでは使えません |
| `Not checked by the hub` | chat closeout card finding (Chat/CloseoutCard.swift:318) | en | Not checked by the hub | Not checked by the Persona server |
|  |  | zh-Hans | hub 没核对 | Persona 服务器没核对 |
|  |  | ja | ハブは未確認 | Persona サーバーは未確認 |
| `Not connected to a hub [Port Presence c03cfc]` | error for port previews and live preview of a computer's port (Code/PortPresence.swift:148, Link/PreviewModel.swift:66) | en | Not connected to a hub | Not connected to a Persona server |
|  |  | zh-Hans | 没有连接 hub | 没有连接 Persona 服务器 |
|  |  | ja | ハブに接続されていません | Persona サーバーに接続されていません |
| `Not connected to a hub [Todo Store 04f822]` | error in to-dos and Assistant task cards (App/TodoStore.swift:794, Tasks/DecisionRow.swift) | en | Not connected to a hub | Not connected to a Persona server |
|  |  | zh-Hans | 未连接 hub | 未连接 Persona 服务器 |
|  |  | ja | ハブに接続されていません | Persona サーバーに接続されていません |
| `Not connected to a hub yet` | error on Lark doc reader and Settings hub update page (Feishu/Docs/FeishuDocReader.swift:38, Settings/HubUpdateViews.swift:43) | en | Not connected to a hub yet | Not connected to a Persona server yet |
|  |  | zh-Hans | 还没有连接 hub | 还没有连接 Persona 服务器 |
|  |  | ja | まだハブに接続されていません | まだ Persona サーバーに接続されていません |
| `Not connected to the hub [App Model 93d955]` | error toast across chat files, sessions, screen share (Modules/ScreenShare/ScreenShareModule.swift:162, Chat/FileAttach.swift, Session/GitPane.swift …) | en | Not connected to the hub | Not connected to the Persona server |
|  |  | zh-Hans | 尚未连接 hub | 尚未连接 Persona 服务器 |
|  |  | ja | ハブに接続されていません | Persona サーバーに接続されていません |
| `Not connected to the hub [Inbox Suggestion Model e21521]` | Inbox suggestion error (Inbox/InboxSuggestionModel.swift:39) | en | Not connected to the hub | Not connected to the Persona server |
|  |  | zh-Hans | 没有连接到 hub | 没有连接到 Persona 服务器 |
|  |  | ja | hubに接続されていません | Persona サーバーに接続されていません |
| `Not connected to the hub yet` | error across Assistant, extensions, Machines, Settings pages (App/AgentsDisplayStore.swift:100, Machines/AddComputerView.swift …) | en | Not connected to the hub yet | Not connected to the Persona server yet |
|  |  | zh-Hans | 还没连接 hub | 还没连接 Persona 服务器 |
|  |  | ja | まだハブに接続していません | まだ Persona サーバーに接続していません |
| `Not connected to the hub.` | saved prompts error (App/SavedPromptStore.swift:74) | en | Not connected to the hub. | Not connected to the Persona server. |
|  |  | zh-Hans | 没有连上 hub。 | 没有连上 Persona 服务器。 |
|  |  | ja | ハブに接続していません。 | Persona サーバーに接続していません。 |
| `Not connected to this agent's hub. The tab was kept.` | error toast when closing an agent tab (App/AppModel.swift:6477) | en | Not connected to this agent's hub. The tab was kept. | Not connected to this agent's Persona server. The tab was kept. |
|  |  | zh-Hans | 未连接到这个 Agent 的 hub，标签已保留 | 未连接到这个 Agent 的 Persona 服务器，标签已保留 |
|  |  | ja | このエージェントのハブに接続されていません。タブは残してあります。 | このエージェントの Persona サーバーに接続されていません。タブは残してあります。 |
| `Not connected to this chat's hub. Nothing was deleted.` | error toast when deleting a chat (App/AppModel.swift:6524) | en | Not connected to this chat's hub. Nothing was deleted. | Not connected to this chat's Persona server. Nothing was deleted. |
|  |  | zh-Hans | 未连接到这个对话的 hub，没有删除 | 未连接到这个对话的 Persona 服务器，没有删除 |
|  |  | ja | このチャットのハブに接続されていないため、削除していません | このチャットの Persona サーバーに接続されていないため、削除していません |
| `Not connected to this computer's hub yet` | terminal list / Claude dirs error on a computer (Chats/HomeTerminalView.swift:515, Chats/TerminalsView.swift:461, Settings/ClaudeDirsSection.swift:70) | en | Not connected to this computer's hub yet | Not connected to this computer's Persona server yet |
|  |  | zh-Hans | 还没连上这台电脑所在的 hub | 还没连上这台电脑所在的 Persona 服务器 |
|  |  | ja | このコンピューターのハブにまだ接続していません | このコンピューターの Persona サーバーにまだ接続していません |
| `Not handed to Persona: nothing syncs or goes to the Inbox, and the assistant can't read it. Anything already stored on the hub is still there and can be deleted.` | Messages settings footer when not handed to Persona (Messages/MessagesViews.swift:83) | en | Not handed to Persona: nothing syncs or goes to the Inbox, and the assistant can't read it. Anything already stored on the hub is still there and can be deleted. | Not handed to Persona: nothing syncs or goes to the Inbox, and the assistant can't read it. Anything already stored on the Persona server is still there and can be deleted. |
|  |  | zh-Hans | 现在不交给 Persona：不同步、不进收件箱，助手读不到。hub 上之前存下的还在，可以删除。 | 现在不交给 Persona：不同步、不进收件箱，助手读不到。Persona 服务器上之前存下的还在，可以删除。 |
|  |  | ja | 現在はPersonaに任せていません。同期せず、受信トレイにも入らず、アシスタントも読めません。以前ハブに保存されたデータは残っており、削除できます。 | 現在はPersonaに任せていません。同期せず、受信トレイにも入らず、アシスタントも読めません。以前 Persona サーバーに保存されたデータは残っており、削除できます。 |
| `Not in use: direct connection to the hub works` | tunnel / local proxy / SSH tunnel status line (Settings/InAppTunnelView.swift:113, LocalProxyView.swift:26, SSHTunnelView.swift:26) | en | Not in use: direct connection to the hub works | Not in use: direct connection to the Persona server works |
|  |  | zh-Hans | 没有使用：直连 hub 正常 | 没有使用：直连 Persona 服务器正常 |
|  |  | ja | 未使用：ハブへの直接接続は正常です | 未使用：Persona サーバーへの直接接続は正常です |
| `Not on this hub yet [Watching for You]` | Watching for You empty state title (Assistant/AssistantWatchesView.swift:38) | en | Not on this hub yet | Not on this Persona server yet |
|  |  | zh-Hans | 这台 hub 还不支持 | 这台 Persona 服务器还不支持 |
|  |  | ja | このハブではまだ使えません | この Persona サーバーではまだ使えません |
| `Not on your hub` | replayed meeting tape caption (Recording/MeetingPage.swift:980) | en | Not on your hub | Not on your Persona server |
|  |  | zh-Hans | 不连 hub | 不连 Persona 服务器 |
|  |  | ja | ハブには送りません | Persona サーバーには送りません |
| `Not on your hub yet [To-dos List]` | to-dos list row second line (Features/Todos/Model/TodosListLayout.swift:550) | en | Not on your hub yet | Not on your Persona server yet |
|  |  | zh-Hans | 还没存到你的 hub | 还没存到你的 Persona 服务器 |
|  |  | ja | まだハブに保存されていません | まだ Persona サーバーに保存されていません |
| `Not paired with a hub yet` | owner call unavailable note title (Calls/OwnerCall.swift:294) | en | Not paired with a hub yet | Not paired with a Persona server yet |
|  |  | zh-Hans | 还没有配对 hub | 还没有配对 Persona 服务器 |
|  |  | ja | まだハブとペアリングしていません | まだ Persona サーバーとペアリングしていません |
| `Not paired with a hub yet. Open Persona on the phone first` | CarPlay voice note (Modules/Voice/CarPlay/CarPlayVoiceSession.swift:9) | en | Not paired with a hub yet. Open Persona on the phone first | Not paired with a Persona server yet. Open Persona on the phone first |
|  |  | zh-Hans | 还没配对 hub，先在手机上打开 Persona | 还没配对 Persona 服务器，先在手机上打开 Persona |
|  |  | ja | まだハブとペアリングしていません。まずiPhoneでPersonaを開いてください | まだ Persona サーバーとペアリングしていません。まずiPhoneでPersonaを開いてください |
| `Not paired yet. Open Persona and connect to a hub first.` | notification / Live Activity button error when no server is paired (Shared/Hubs.swift:1039) | en | Not paired yet. Open Persona and connect to a hub first. | Not paired yet. Open Persona and connect to a Persona server first. |
|  |  | zh-Hans | 还没配对。先打开 Persona 连接 hub。 | 还没配对。先打开 Persona 连接 Persona 服务器。 |
|  |  | ja | まだペアリングされていません。先にPersonaを開いてハブに接続してください。 | まだペアリングされていません。先にPersonaを開いて Persona サーバーに接続してください。 |
| `Not paired yet. Open Persona and scan the QR code your hub shows.` | Siri / Shortcuts error sentence (Intents/IntentSupport.swift:104) | en | Not paired yet. Open Persona and scan the QR code your hub shows. | Not paired yet. Open Persona and scan the QR code your Persona server shows. |
|  |  | zh-Hans | 还没配对。先打开 Persona，扫 hub 给出的二维码。 | 还没配对。先打开 Persona，扫 Persona 服务器给出的二维码。 |
|  |  | ja | まだペアリングされていません。Persona を開いて、hub が表示する QR コードを読み取ってください。 | まだペアリングされていません。Persona を開いて、Persona サーバーが表示する QR コードを読み取ってください。 |
| `Not sent: the hub's rules don't allow it` | Inbox connector thread send error (Inbox/ConnectorThread/ConnectorThreadModels.swift:381) | en | Not sent: the hub's rules don't allow it | Not sent: the Persona server's rules don't allow it |
|  |  | zh-Hans | 没有发送：hub 的规则不允许 | 没有发送：Persona 服务器的规则不允许 |
|  |  | ja | 送信されませんでした：hub のルールで許可されていません | 送信されませんでした：Persona サーバーのルールで許可されていません |
| `Not sure yet whether the hub supports voice` | voice unavailable note title (Voice/VoiceNotes.swift:78) | en | Not sure yet whether the hub supports voice | Not sure yet whether the Persona server supports voice |
|  |  | zh-Hans | 还不知道 hub 支不支持语音 | 还不知道 Persona 服务器支不支持语音 |
|  |  | ja | ハブが音声に対応しているかまだ分かりません | Persona サーバーが音声に対応しているかまだ分かりません |
| `Not Your Hub [Hub Address]` | Connection Details: address outcome label (App/HubAddressBoard.swift:160) | en | Not Your Hub | Not Your Persona Server |
|  |  | zh-Hans | 不是你的 hub | 不是你的 Persona 服务器 |
|  |  | ja | 別のハブ | 別の Persona サーバー |
| `Nothing was stored and nothing was turned on. The apps have no switch for this yet: it is turned on in the assistant's configuration file on the hub's computer (%@).` | rule suggestion result in Assistant (Shared/RuleSuggestion.swift:138) | en | Nothing was stored and nothing was turned on. The apps have no switch for this yet: it is turned on in the assistant's configuration file on the hub's computer (%1$@). | Nothing was stored and nothing was turned on. The apps have no switch for this yet: it is turned on in the assistant's configuration file on the computer running the Persona server (%1$@). |
|  |  | zh-Hans | 没有保存任何规则，也没有开启任何设置。App 里暂时还没有这个开关：要在 hub 所在机器上助手的配置文件里开启（%1$@）。 | 没有保存任何规则，也没有开启任何设置。App 里暂时还没有这个开关：要在运行 Persona 服务器的电脑上助手的配置文件里开启（%1$@）。 |
|  |  | ja | 何も保存されず、何もオンになっていません。このスイッチはまだアプリにありません。ハブのコンピュータにあるアシスタントの設定ファイル（%1$@）でオンにします。 | 何も保存されず、何もオンになっていません。このスイッチはまだアプリにありません。Persona サーバーを動かしているコンピューターにあるアシスタントの設定ファイル（%1$@）でオンにします。 |
| `Off by default. After you enable this, a workout of at least 10 minutes is reported right after it is saved to Health, even while Persona is closed: its measurements go to your hub to create a report. Older workouts are not imported. Reports already submitted may finish after you turn this off.` | Settings › workout reports footer (Settings/WorkoutReportSettingsView.swift:20) | en | Off by default. After you enable this, a workout of at least 10 minutes is reported right after it is saved to Health, even while Persona is closed: its measurements go to your hub to create a report. Older workouts are not imported. Reports already submitted may finish after you turn this off. | Off by default. After you enable this, a workout of at least 10 minutes is reported right after it is saved to Health, even while Persona is closed: its measurements go to your Persona server to create a report. Older workouts are not imported. Reports already submitted may finish after you turn this off. |
|  |  | zh-Hans | 默认关闭。开启后，至少持续 10 分钟的运动一存进「健康」就会生成报告，Persona 没打开也一样：运动数据会发送到你的 hub 生成报告。不导入开启前的运动。关闭后，已提交的报告仍可能完成。 | 默认关闭。开启后，至少持续 10 分钟的运动一存进「健康」就会生成报告，Persona 没打开也一样：运动数据会发送到你的 Persona 服务器生成报告。不导入开启前的运动。关闭后，已提交的报告仍可能完成。 |
|  |  | ja | 初期設定はオフです。有効にすると、10分以上のワークアウトがヘルスケアに保存された直後に、Persona を開いていなくてもレポートを作成します。測定データは hub に送信されます。有効にする前の運動は取り込みません。オフにしても、送信済みのレポートは完了する場合があります。 | 初期設定はオフです。有効にすると、10分以上のワークアウトがヘルスケアに保存された直後に、Persona を開いていなくてもレポートを作成します。測定データは Persona サーバーに送信されます。有効にする前の運動は取り込みません。オフにしても、送信済みのレポートは完了する場合があります。 |
| `Off by default. After you enable this, opening Persona checks for new workouts of at least 10 minutes and sends their measurements to your hub to create a report. Older workouts are not imported. Reports already submitted may finish after you turn this off.` | Settings › workout reports footer (Settings/WorkoutReportSettingsView.swift:22) | en | Off by default. After you enable this, opening Persona checks for new workouts of at least 10 minutes and sends their measurements to your hub to create a report. Older workouts are not imported. Reports already submitted may finish after you turn this off. | Off by default. After you enable this, opening Persona checks for new workouts of at least 10 minutes and sends their measurements to your Persona server to create a report. Older workouts are not imported. Reports already submitted may finish after you turn this off. |
|  |  | zh-Hans | 默认关闭。开启后，打开 Persona 会检查新完成且至少持续 10 分钟的运动，并将运动数据发送到你的 hub 生成报告。不导入开启前的运动。关闭后，已提交的报告仍可能完成。 | 默认关闭。开启后，打开 Persona 会检查新完成且至少持续 10 分钟的运动，并将运动数据发送到你的 Persona 服务器生成报告。不导入开启前的运动。关闭后，已提交的报告仍可能完成。 |
|  |  | ja | 初期設定はオフです。有効にすると、Persona を開いた際に新しい10分以上のワークアウトを確認し、測定データを hub に送信してレポートを作成します。有効にする前の運動は取り込みません。オフにしても、送信済みのレポートは完了する場合があります。 | 初期設定はオフです。有効にすると、Persona を開いた際に新しい10分以上のワークアウトを確認し、測定データを Persona サーバーに送信してレポートを作成します。有効にする前の運動は取り込みません。オフにしても、送信済みのレポートは完了する場合があります。 |
| `Off by default. When on, you can send this phone's clipboard to this computer and get the computer's here. Nothing is kept on the hub.` | computer page › clipboard section footer (Machines/ClipboardSection.swift:24) | en | Off by default. When on, you can send this phone's clipboard to this computer and get the computer's here. Nothing is kept on the hub. | Off by default. When on, you can send this phone's clipboard to this computer and get the computer's here. Nothing is kept on the Persona server. |
|  |  | zh-Hans | 默认关闭。打开后，可以把手机的剪贴板发到这台电脑，也能把电脑的剪贴板取到手机上；内容不会留在 hub 上。 | 默认关闭。打开后，可以把手机的剪贴板发到这台电脑，也能把电脑的剪贴板取到手机上；内容不会留在 Persona 服务器上。 |
|  |  | ja | 既定ではオフです。オンにすると、このスマートフォンのクリップボードをこのコンピュータに送ったり、コンピュータのクリップボードをここに取り込んだりできます。内容は hub に残りません。 | 既定ではオフです。オンにすると、このスマートフォンのクリップボードをこのコンピュータに送ったり、コンピュータのクリップボードをここに取り込んだりできます。内容は Persona サーバーに残りません。 |
| `Off on this hub` | watch complication / Control Center control / home widget second line, very short (PersonaWatchWidgets/MeetingRecordingComplicationView.swift:39, PersonaWidgets/MeetingRecordingControl.swift:24, Shared/HomeWidgets/HomeWidgetViews.swift:1697) | en | Off on this hub | Off |
|  |  | zh-Hans | 这台 hub 已关闭 | 已关闭 |
|  |  | ja | このhubではオフ | オフ |
| `On the Hub [Meeting Transcription]` | meeting transcription mode name, start menu and Settings › Meetings (Recording/MeetingTranscriptionViews.swift:12) | en | On the Hub | On the Persona Server |
|  |  | zh-Hans | 在 hub 上 | 在 Persona 服务器上 |
|  |  | ja | ハブで | Persona サーバーで |
| `On the hub machine (NAS), change PERSONA_IMAGE in the .env next to the compose file to:` | Settings hub update page, Docker steps (Settings/HubUpdateViews.swift:644) | en | On the hub machine (NAS), change PERSONA_IMAGE in the .env next to the compose file to: | On the computer running the Persona server (NAS), change PERSONA_IMAGE in the .env next to the compose file to: |
|  |  | zh-Hans | 在 hub 所在的机器（NAS）上，把 compose 文件旁边 .env 里的 PERSONA_IMAGE 改成： | 在运行 Persona 服务器的电脑（NAS）上，把 compose 文件旁边 .env 里的 PERSONA_IMAGE 改成： |
|  |  | ja | ハブのマシン（NAS）で、composeファイルの隣にある.envのPERSONA_IMAGEを次のように変更します： | Persona サーバーを動かしているコンピューター（NAS）で、composeファイルの隣にある.envのPERSONA_IMAGEを次のように変更します： |
| `On the hub machine (NAS), run this in the compose file's directory:` | Settings hub update page, Docker steps (Settings/HubUpdateViews.swift:648) | en | On the hub machine (NAS), run this in the compose file's directory: | On the computer running the Persona server (NAS), run this in the compose file's directory: |
|  |  | zh-Hans | 在 hub 所在的机器（NAS）上，compose 文件所在的目录里运行： | 在运行 Persona 服务器的电脑（NAS）上，compose 文件所在的目录里运行： |
|  |  | ja | ハブのマシン（NAS）で、composeファイルのあるディレクトリで次を実行します： | Persona サーバーを動かしているコンピューター（NAS）で、composeファイルのあるディレクトリで次を実行します： |
| `On the same Wi-Fi or Tailscale as your computer, the screen comes straight from it, faster and steadier. Turned off, it always goes through your hub.` | live screen settings footer (Modules/ScreenShare/LiveScreenSettingsView.swift:33) | en | On the same Wi-Fi or Tailscale as your computer, the screen comes straight from it, faster and steadier. Turned off, it always goes through your hub. | On the same Wi-Fi or Tailscale as your computer, the screen comes straight from it, faster and steadier. Turned off, it always goes through your Persona server. |
|  |  | zh-Hans | 和电脑在同一 Wi-Fi 或 Tailscale 上时，画面直接从电脑传过来，更快更稳。关掉后始终经 hub 中转。 | 和电脑在同一 Wi-Fi 或 Tailscale 上时，画面直接从电脑传过来，更快更稳。关掉后始终经 Persona 服务器中转。 |
|  |  | ja | コンピュータと同じ Wi-Fi や Tailscale にいるときは、画面がコンピュータから直接届き、速く安定します。オフにすると、常にハブを経由します。 | コンピュータと同じ Wi-Fi や Tailscale にいるときは、画面がコンピュータから直接届き、速く安定します。オフにすると、常に Persona サーバーを経由します。 |
| `Once the hub is connected, the hub machine and the computers it connects to appear here.` | Machines page empty state (Machines/MachinesView.swift:267) | en | Once the hub is connected, the hub machine and the computers it connects to appear here. | Once the Persona server is connected, the computer running the Persona server and the computers it connects to appear here. |
|  |  | zh-Hans | hub 连上后，这里会显示 hub 所在的机器和它接入的各台电脑。 | Persona 服务器连上后，这里会显示运行 Persona 服务器的电脑和它接入的各台电脑。 |
|  |  | ja | ハブに接続すると、ハブのマシンと接続されたコンピューターがここに表示されます。 | Persona サーバーに接続すると、Persona サーバーを動かしているコンピューターと接続されたコンピューターがここに表示されます。 |
| `Only changes the name on this device. Leave empty to use the hub's own name.` | Hub Connection page, rename group alert (Settings/HubsView.swift:48) | en | Only changes the name on this device. Leave empty to use the hub's own name. | Only changes the name on this device. Leave empty to use the Persona server's own name. |
|  |  | zh-Hans | 只改这台设备上的叫法；留空用 hub 自己的名字。 | 只改这台设备上的叫法；留空用 Persona 服务器自己的名字。 |
|  |  | ja | このデバイス上の呼び名だけを変更します。空欄にするとハブ自身の名前を使います。 | このデバイス上の呼び名だけを変更します。空欄にすると Persona サーバー自身の名前を使います。 |
| `Only connect to a hub you set up yourself or trust. It will see this device and can send it notifications.` | pairing confirmation (App/PairConfirmation.swift:49) | en | Only connect to a hub you set up yourself or trust. It will see this device and can send it notifications. | Only connect to a Persona server you set up yourself or trust. It will see this device and can send it notifications. |
|  |  | zh-Hans | 只连接你自己搭的或信任的 hub。连接后它能看到这台设备，也能给它发通知。 | 只连接你自己搭的或信任的 Persona 服务器。连接后它能看到这台设备，也能给它发通知。 |
|  |  | ja | 自分で設定したハブか、信頼できるハブにだけ接続してください。接続すると、このデバイスを認識し、通知を送れるようになります。 | 自分で設定した Persona サーバーか、信頼できる Persona サーバーにだけ接続してください。接続すると、このデバイスを認識し、通知を送れるようになります。 |
| `Only for a hub published through Cloudflare Access: the service token's Client ID and Client Secret. Kept with this hub's pairing in the keychain.` | pairing sheet, Cloudflare Access footer (Settings/SettingsView.swift:1350) | en | Only for a hub published through Cloudflare Access: the service token's Client ID and Client Secret. Kept with this hub's pairing in the keychain. | Only for a Persona server published through Cloudflare Access: the service token's Client ID and Client Secret. Kept with this Persona server's pairing in the keychain. |
|  |  | zh-Hans | 仅用于通过 Cloudflare Access 发布的 hub：填服务令牌的 Client ID 和 Client Secret，和这台 hub 的配对一起保存在钥匙串里。 | 仅用于通过 Cloudflare Access 发布的 Persona 服务器：填服务令牌的 Client ID 和 Client Secret，和这台 Persona 服务器的配对一起保存在钥匙串里。 |
|  |  | ja | Cloudflare Access 経由で公開しているハブの場合のみ、サービストークンの Client ID と Client Secret を入力します。このハブのペアリングと一緒にキーチェーンに保存されます。 | Cloudflare Access 経由で公開している Persona サーバーの場合のみ、サービストークンの Client ID と Client Secret を入力します。この Persona サーバーのペアリングと一緒にキーチェーンに保存されます。 |
| `Only if the proxy asks for one. It's kept with this hub's pairing in the keychain.` | local proxy settings footer (Settings/LocalProxyView.swift:94) | en | Only if the proxy asks for one. It's kept with this hub's pairing in the keychain. | Only if the proxy asks for one. It's kept with this Persona server's pairing in the keychain. |
|  |  | zh-Hans | 代理要求登录时才需要填。它和这台 hub 的配对信息一起保存在钥匙串里。 | 代理要求登录时才需要填。它和这台 Persona 服务器的配对信息一起保存在钥匙串里。 |
|  |  | ja | プロキシがログインを求める場合だけ入力します。このハブのペアリング情報と一緒にキーチェーンに保存されます。 | プロキシがログインを求める場合だけ入力します。この Persona サーバーのペアリング情報と一緒にキーチェーンに保存されます。 |
| `Only sites and counts are listed, never cookie contents. Imported files are read on your phone, and only the sites you check go through the hub straight to this Mac. The hub keeps nothing, and the assistant can't see or import them.` | Mac computer page › browser logins footer (Machines/BrowserLoginsSection.swift:59) | en | Only sites and counts are listed, never cookie contents. Imported files are read on your phone, and only the sites you check go through the hub straight to this Mac. The hub keeps nothing, and the assistant can't see or import them. | Only sites and counts are listed, never cookie contents. Imported files are read on your phone, and only the sites you check go through the Persona server straight to this Mac. The Persona server keeps nothing, and the assistant can't see or import them. |
|  |  | zh-Hans | 只列网站和条数，不显示 cookie 的内容。导入的文件在手机上解析，只把你勾选的网站经 hub 直接发给这台 Mac，hub 不保存；助手看不到也导不了。 | 只列网站和条数，不显示 cookie 的内容。导入的文件在手机上解析，只把你勾选的网站经 Persona 服务器直接发给这台 Mac，Persona 服务器不保存；助手看不到也导不了。 |
|  |  | ja | サイトと件数のみを表示し、Cookieの内容は表示しません。インポートしたファイルはスマートフォン上で解析され、選択したサイトだけがハブ経由でこのMacに直接送られます。ハブには保存されず、アシスタントが閲覧やインポートをすることもできません。 | サイトと件数のみを表示し、Cookieの内容は表示しません。インポートしたファイルはスマートフォン上で解析され、選択したサイトだけが Persona サーバー経由でこのMacに直接送られます。Persona サーバーには保存されず、アシスタントが閲覧やインポートをすることもできません。 |
| `Only the person who manages this hub can change it. [Agent Sharing]` | agent sharing guidance (Features/AgentSharing/AgentSharingGuidance.swift:139) | en | Only the person who manages this hub can change it. | Only the person who manages this Persona server can change it. |
|  |  | zh-Hans | 只有管理这个 Hub 的人可以更改此设置。 | 只有管理这台 Persona 服务器的人可以更改此设置。 |
|  |  | ja | このハブの管理者のみが変更できます。 | この Persona サーバーの管理者のみが変更できます。 |
| `Only this device can open this address. To sign in on another device, connect through the hub's address first, then generate a code.` | Connect a new device page (Settings/ConnectDeviceView.swift:244) | en | Only this device can open this address. To sign in on another device, connect through the hub's address first, then generate a code. | Only this device can open this address. To sign in on another device, connect through the Persona server's address first, then generate a code. |
|  |  | zh-Hans | 这个地址只有这台设备能打开。要在别的设备上登录，先换成 hub 的地址连接，再生成。 | 这个地址只有这台设备能打开。要在别的设备上登录，先换成 Persona 服务器的地址连接，再生成。 |
|  |  | ja | このアドレスはこのデバイスでしか開けません。別のデバイスでログインするには、先にハブのアドレスで接続し直してから生成してください。 | このアドレスはこのデバイスでしか開けません。別のデバイスでログインするには、先に Persona サーバーのアドレスで接続し直してから生成してください。 |
| `Only this hub is disconnected; the group stays connected through its other hubs.` | Hub Connection page, disconnect one server dialog (Settings/HubsView.swift:59) | en | Only this hub is disconnected; the group stays connected through its other hubs. | Only this Persona server is disconnected; the group stays connected through its other servers. |
|  |  | zh-Hans | 只断开这一台：这一组还经组里别的 hub 连着。 | 只断开这一台：这一组还经组里别的 Persona 服务器连着。 |
|  |  | ja | このハブだけを切断します。グループはほかのハブ経由で接続されたままです。 | この Persona サーバーだけを切断します。グループはほかの Persona サーバー経由で接続されたままです。 |
| `Open Persona to select and sync a hub before logging water.` | Log Water shortcut error (Shared/LogWaterIntent.swift:39) | en | Open Persona to select and sync a hub before logging water. | Open Persona to select and sync a Persona server before logging water. |
|  |  | zh-Hans | 先打开 Persona，选择并同步 hub，再记水量。 | 先打开 Persona，选择并同步 Persona 服务器，再记水量。 |
|  |  | ja | Persona を開いてハブを選び、同期してから水分を記録してください。 | Persona を開いて Persona サーバーを選び、同期してから水分を記録してください。 |
| `Open Persona to select and sync a hub before telling Health.` | Tell Health shortcut error (Shared/TellHealthIntent.swift:73, TellHealthPreview.swift:17) | en | Open Persona to select and sync a hub before telling Health. | Open Persona to select and sync a Persona server before telling Health. |
|  |  | zh-Hans | 请先打开 Persona，选择并同步中枢，再告诉健康。 | 请先打开 Persona，选择并同步 Persona 服务器，再告诉健康。 |
|  |  | ja | 先にPersonaを開き、ハブを選んで同期してからヘルスケアに伝えてください。 | 先にPersonaを開き、Persona サーバーを選んで同期してからヘルスケアに伝えてください。 |
| `Opening a conversation or an Agent no longer clears Unread; use Mark as Read in the chat's More menu or the row's menu. Off by default. Saved on the hub, so every device matches.` | Settings › Agents footer (Settings/SettingsAgentView.swift:86) | en | Opening a conversation or an Agent no longer clears Unread; use Mark as Read in the chat's More menu or the row's menu. Off by default. Saved on the hub, so every device matches. | Opening a conversation or an Agent no longer clears Unread; use Mark as Read in the chat's More menu or the row's menu. Off by default. Saved on the Persona server, so every device matches. |
|  |  | zh-Hans | 打开会话或 Agent 时不再自动清除未读，需在聊天的“更多”菜单或行菜单里点“标记已读”。默认关闭。保存在 hub 上，所有设备保持一致。 | 打开会话或 Agent 时不再自动清除未读，需在聊天的“更多”菜单或行菜单里点“标记已读”。默认关闭。保存在 Persona 服务器上，所有设备保持一致。 |
|  |  | ja | 会話や Agent を開いても未読は消えません。チャットの「その他」メニューまたは行のメニューの「既読にする」を使います。既定はオフ。hub に保存され、すべてのデバイスで共通です。 | 会話や Agent を開いても未読は消えません。チャットの「その他」メニューまたは行のメニューの「既読にする」を使います。既定はオフ。Persona サーバーに保存され、すべてのデバイスで共通です。 |
| `Optional. Leave empty to use your hub's address, or enter a separate web address such as https://share.example.com. [Sharing Site]` | Settings › sharing site address hint (Settings/SharingSiteSettingsView.swift:344) | en | Optional. Leave empty to use your hub's address, or enter a separate web address such as https://share.example.com. | Optional. Leave empty to use your Persona server's address, or enter a separate web address such as https://share.example.com. |
|  |  | zh-Hans | 可选项。留空将继续使用 Hub 默认地址，或输入单独的分享网址（如 https://share.example.com）。 | 可选项。留空将继续使用 Persona 服务器默认地址，或输入单独的分享网址（如 https://share.example.com）。 |
|  |  | ja | 任意項目です。空のままにするとハブのアドレスを使用します。別ドメインを使う場合は https://share.example.com のように入力してください。 | 任意項目です。空のままにすると Persona サーバーのアドレスを使用します。別ドメインを使う場合は https://share.example.com のように入力してください。 |
| `Outlook sign-in uses an app you register yourself in Microsoft Entra (free; register once and this hub keeps using it):⏎1. Open entra.microsoft.com with a Microsoft account, then App registrations → New registration.⏎2. For supported account types, choose “Accounts in any organizational directory and personal Microsoft accounts”.⏎3. For the redirect URI platform, choose “Public client/native (mobile & desktop)” and enter the address above.⏎4. Under Authentication, set “Allow public client flows” to “Yes”.⏎5. Under API permissions, add IMAP.AccessAsUser.All and SMTP.Send (delegated permissions).⏎6. Enter the “Application (client) ID” from the Overview page here.⏎For detailed steps, see docs/extensions/mail.md, “Outlook Connection”.` | mail › Outlook setup instructions (Mail/MailOutlookViews.swift:85) | en | Outlook sign-in uses an app you register yourself in Microsoft Entra (free; register once and this hub keeps using it):⏎1. Open entra.microsoft.com with a Microsoft account, then App registrations → New registration.⏎2. For supported account types, choose “Accounts in any organizational directory and personal Microsoft accounts”.⏎3. For the redirect URI platform, choose “Public client/native (mobile & desktop)” and enter the address above.⏎4. Under Authentication, set “Allow public client flows” to “Yes”.⏎5. Under API permissions, add IMAP.AccessAsUser.All and SMTP.Send (delegated permissions).⏎6. Enter the “Application (client) ID” from the Overview page here.⏎For detailed steps, see docs/extensions/mail.md, “Outlook 接入方式”. | Outlook sign-in uses an app you register yourself in Microsoft Entra (free; register once and this Persona server keeps using it):⏎1. Open entra.microsoft.com with a Microsoft account, then App registrations → New registration.⏎2. For supported account types, choose “Accounts in any organizational directory and personal Microsoft accounts”.⏎3. For the redirect URI platform, choose “Public client/native (mobile & desktop)” and enter the address above.⏎4. Under Authentication, set “Allow public client flows” to “Yes”.⏎5. Under API permissions, add IMAP.AccessAsUser.All and SMTP.Send (delegated permissions).⏎6. Enter the “Application (client) ID” from the Overview page here.⏎For detailed steps, see docs/extensions/mail.md, “Outlook 接入方式”. |
|  |  | zh-Hans | Outlook 登录用你自己在 Microsoft Entra 注册的应用（免费，注册一次，这个 hub 以后都用它）：⏎1. 用微软账号打开 entra.microsoft.com，「应用注册」→「新注册」；⏎2. 支持的帐户类型选「任何组织目录中的帐户和个人 Microsoft 帐户」；⏎3. 重定向 URI 平台选「公共客户端/本机(移动和桌面)」，填上面这个地址；⏎4. 「身份验证」里把「允许公共客户端流」设为「是」；⏎5. 「API 权限」添加 IMAP.AccessAsUser.All 和 SMTP.Send（委托的权限）；⏎6. 把「概述」页的「应用程序(客户端) ID」填到这里。⏎详细步骤见说明文档 docs/extensions/mail.md「Outlook 接入方式」。 | Outlook 登录用你自己在 Microsoft Entra 注册的应用（免费，注册一次，这台 Persona 服务器以后都用它）：⏎1. 用微软账号打开 entra.microsoft.com，「应用注册」→「新注册」；⏎2. 支持的帐户类型选「任何组织目录中的帐户和个人 Microsoft 帐户」；⏎3. 重定向 URI 平台选「公共客户端/本机(移动和桌面)」，填上面这个地址；⏎4. 「身份验证」里把「允许公共客户端流」设为「是」；⏎5. 「API 权限」添加 IMAP.AccessAsUser.All 和 SMTP.Send（委托的权限）；⏎6. 把「概述」页的「应用程序(客户端) ID」填到这里。⏎详细步骤见说明文档 docs/extensions/mail.md「Outlook 接入方式」。 |
|  |  | ja | OutlookのサインインにはMicrosoft Entraで自分で登録したアプリを使います（無料。一度登録すれば、このハブでずっと使えます）：⏎1. Microsoftアカウントでentra.microsoft.comを開き、「アプリの登録」→「新規登録」を選びます。⏎2. サポートされているアカウントの種類で「任意の組織ディレクトリ内のアカウントと個人のMicrosoftアカウント」を選びます。⏎3. リダイレクトURIのプラットフォームで「パブリック クライアント/ネイティブ(モバイルとデスクトップ)」を選び、上のアドレスを入力します。⏎4. 「認証」で「パブリック クライアント フローを許可する」を「はい」にします。⏎5. 「APIのアクセス許可」でIMAP.AccessAsUser.AllとSMTP.Send（委任されたアクセス許可）を追加します。⏎6. 「概要」ページの「アプリケーション(クライアント) ID」をここに入力します。⏎詳しい手順はdocs/extensions/mail.mdの「Outlook接入方式」をご覧ください。 | OutlookのサインインにはMicrosoft Entraで自分で登録したアプリを使います（無料。一度登録すれば、この Persona サーバーでずっと使えます）：⏎1. Microsoftアカウントでentra.microsoft.comを開き、「アプリの登録」→「新規登録」を選びます。⏎2. サポートされているアカウントの種類で「任意の組織ディレクトリ内のアカウントと個人のMicrosoftアカウント」を選びます。⏎3. リダイレクトURIのプラットフォームで「パブリック クライアント/ネイティブ(モバイルとデスクトップ)」を選び、上のアドレスを入力します。⏎4. 「認証」で「パブリック クライアント フローを許可する」を「はい」にします。⏎5. 「APIのアクセス許可」でIMAP.AccessAsUser.AllとSMTP.Send（委任されたアクセス許可）を追加します。⏎6. 「概要」ページの「アプリケーション(クライアント) ID」をここに入力します。⏎詳しい手順はdocs/extensions/mail.mdの「Outlook接入方式」をご覧ください。 |
| `Pair this device with a hub to call Persona.` | owner call unavailable note (Calls/OwnerCall.swift:295) | en | Pair this device with a hub to call Persona. | Pair this device with a Persona server to call Persona. |
|  |  | zh-Hans | 这台设备配对 hub 后才能打给 Persona。 | 这台设备配对 Persona 服务器后才能打给 Persona。 |
|  |  | ja | Persona に電話するには、このデバイスをハブとペアリングしてください。 | Persona に電話するには、このデバイスを Persona サーバーとペアリングしてください。 |
| `People outside your network won't be able to open shared links until you set a public internet address that reaches this hub. [Sharing Site]` | Settings › sharing site warning (Settings/SharingSiteSettingsView.swift:224) | en | People outside your network won't be able to open shared links until you set a public internet address that reaches this hub. | People outside your network won't be able to open shared links until you set a public internet address that reaches this Persona server. |
|  |  | zh-Hans | 在设置可访问此 Hub 的公网地址之前，你网络之外的人无法打开分享链接。 | 在设置可访问此 Persona 服务器的公网地址之前，你网络之外的人无法打开分享链接。 |
|  |  | ja | このハブに到達できる公開インターネットアドレスを設定するまで、ネットワーク外の人は共有リンクを開けません。 | この Persona サーバーに到達できる公開インターネットアドレスを設定するまで、ネットワーク外の人は共有リンクを開けません。 |
| `Persona assistant (Claude on the hub)` | Assistant top bar › Copy Info text (Assistant/AssistantTopBar.swift:948) | en | Persona assistant (Claude on the hub) | Persona assistant (Claude on the Persona server) |
|  |  | zh-Hans | Persona 助手（hub 上的 Claude） | Persona 助手（Persona 服务器上的 Claude） |
|  |  | ja | Personaアシスタント（ハブ上のClaude） | Personaアシスタント（Persona サーバー上のClaude） |
| `Persona can read the data you turn on through phone_* tools; writes such as new events or reminders ask you on the phone first. iOS asks for permission the first time Persona uses one, or when you turn it on here; Apple Health asks only here. If you denied it before, you'll go to Settings. The hub can reach the phone only while Persona is in the foreground (or just moved to the background). iOS doesn't expose Messages, Notes, or third-party app data.` | Settings › phone data footer (Settings/SettingsView.swift:713) | en | Persona can read the data you turn on through phone_* tools; writes such as new events or reminders ask you on the phone first. iOS asks for permission the first time Persona uses one, or when you turn it on here; Apple Health asks only here. If you denied it before, you'll go to Settings. The hub can reach the phone only while Persona is in the foreground (or just moved to the background). iOS doesn't expose Messages, Notes, or third-party app data. | Persona can read the data you turn on through phone_* tools; writes such as new events or reminders ask you on the phone first. iOS asks for permission the first time Persona uses one, or when you turn it on here; Apple Health asks only here. If you denied it before, you'll go to Settings. The Persona server can reach the phone only while Persona is in the foreground (or just moved to the background). iOS doesn't expose Messages, Notes, or third-party app data. |
|  |  | zh-Hans | 打开的数据，Persona 可以通过 phone_* 工具读取；新建日程、提醒等写操作会先在手机上问你。Persona 第一次用到某项数据时，或你在这里打开它时，系统会请求权限；Apple 健康只在这里请求。以前拒绝过的会跳到系统设置。Persona 在前台（或刚切到后台）时，hub 才能调到手机。iOS 不开放短信、备忘录、第三方 App 的数据。 | 打开的数据，Persona 可以通过 phone_* 工具读取；新建日程、提醒等写操作会先在手机上问你。Persona 第一次用到某项数据时，或你在这里打开它时，系统会请求权限；Apple 健康只在这里请求。以前拒绝过的会跳到系统设置。Persona 在前台（或刚切到后台）时，Persona 服务器才能调到手机。iOS 不开放短信、备忘录、第三方 App 的数据。 |
|  |  | ja | オンにしたデータは、Personaがphone_*ツールで読み取れます。予定やリマインダーの作成などの書き込みは、先にiPhoneで確認します。Personaが初めて使うとき、またはここでオンにしたときに、システムの許可を求めます（Apple ヘルスケアはここでのみ）。以前に拒否した場合は設定に移動します。ハブがiPhoneにアクセスできるのは、Personaがフォアグラウンドにある（またはバックグラウンドに移った直後の）ときだけです。iOSではメッセージ、メモ、他社製Appのデータは利用できません。 | オンにしたデータは、Personaがphone_*ツールで読み取れます。予定やリマインダーの作成などの書き込みは、先にiPhoneで確認します。Personaが初めて使うとき、またはここでオンにしたときに、システムの許可を求めます（Apple ヘルスケアはここでのみ）。以前に拒否した場合は設定に移動します。Persona サーバーがiPhoneにアクセスできるのは、Personaがフォアグラウンドにある（またはバックグラウンドに移った直後の）ときだけです。iOSではメッセージ、メモ、他社製Appのデータは利用できません。 |
| `Persona can read the data you turn on through phone_* tools; writes such as new events or reminders ask you on the phone first. Turning one on requests system permission; if you denied it before, you'll go to Settings. The hub can reach the phone only while Persona is in the foreground (or just moved to the background). iOS doesn't expose Messages, Notes, or third-party app data.` | Settings › phone data footer (Settings/SettingsView.swift:715) | en | Persona can read the data you turn on through phone_* tools; writes such as new events or reminders ask you on the phone first. Turning one on requests system permission; if you denied it before, you'll go to Settings. The hub can reach the phone only while Persona is in the foreground (or just moved to the background). iOS doesn't expose Messages, Notes, or third-party app data. | Persona can read the data you turn on through phone_* tools; writes such as new events or reminders ask you on the phone first. Turning one on requests system permission; if you denied it before, you'll go to Settings. The Persona server can reach the phone only while Persona is in the foreground (or just moved to the background). iOS doesn't expose Messages, Notes, or third-party app data. |
|  |  | zh-Hans | 打开的数据，Persona 可以通过 phone_* 工具读取；新建日程、提醒等写操作会先在手机上问你。打开时会请求系统权限，以前拒绝过的会跳到系统设置。Persona 在前台（或刚切到后台）时，hub 才能调到手机。iOS 不开放短信、备忘录、第三方 App 的数据。 | 打开的数据，Persona 可以通过 phone_* 工具读取；新建日程、提醒等写操作会先在手机上问你。打开时会请求系统权限，以前拒绝过的会跳到系统设置。Persona 在前台（或刚切到后台）时，Persona 服务器才能调到手机。iOS 不开放短信、备忘录、第三方 App 的数据。 |
|  |  | ja | オンにしたデータは、Personaがphone_*ツールで読み取れます。予定やリマインダーの作成などの書き込みは、先にiPhoneで確認します。オンにするとシステムの許可を求め、以前に拒否した場合は設定に移動します。ハブがiPhoneにアクセスできるのは、Personaがフォアグラウンドにある（またはバックグラウンドに移った直後の）ときだけです。iOSではメッセージ、メモ、他社製Appのデータは利用できません。 | オンにしたデータは、Personaがphone_*ツールで読み取れます。予定やリマインダーの作成などの書き込みは、先にiPhoneで確認します。オンにするとシステムの許可を求め、以前に拒否した場合は設定に移動します。Persona サーバーがiPhoneにアクセスできるのは、Personaがフォアグラウンドにある（またはバックグラウンドに移った直後の）ときだけです。iOSではメッセージ、メモ、他社製Appのデータは利用できません。 |
| `Persona couldn't reach the part of the hub that makes links. Try again in a moment. [Agent Sharing]` | agent sharing guidance (Features/AgentSharing/AgentSharingGuidance.swift:116) | en | Persona couldn't reach the part of the hub that makes links. Try again in a moment. | Persona couldn't reach the part of the Persona server that makes links. Try again in a moment. |
|  |  | zh-Hans | Persona 暂时无法连接到 Hub 上生成链接的服务，请稍后再试。 | Persona 暂时无法连接到 Persona 服务器上生成链接的服务，请稍后再试。 |
|  |  | ja | リンクを作成するハブの機能に接続できませんでした。しばらくしてからもう一度お試しください。 | リンクを作成する Persona サーバーの機能に接続できませんでした。しばらくしてからもう一度お試しください。 |
| `Persona installs Persona Link over the current SSH connection. The computer then connects to the hub by itself, from any network.⏎⏎It disconnects once. Agents in a terminal keep running; an assistant reply being written stops. Its name, settings and history stay.⏎⏎If it fails, Persona tries to put it back on SSH.` | computer page › switch to Persona Link sheet (Machines/LinkSwitchView.swift:72) | en | Persona installs Persona Link over the current SSH connection. The computer then connects to the hub by itself, from any network.⏎⏎It disconnects once. Agents in a terminal keep running; an assistant reply being written stops. Its name, settings and history stay.⏎⏎If it fails, Persona tries to put it back on SSH. | Persona installs Persona Link over the current SSH connection. The computer then connects to the Persona server by itself, from any network.⏎⏎It disconnects once. Agents in a terminal keep running; an assistant reply being written stops. Its name, settings and history stay.⏎⏎If it fails, Persona tries to put it back on SSH. |
|  |  | zh-Hans | Persona 会通过现在的 SSH 连接安装 Persona Link，之后电脑会自己连上 hub，在任何网络里都能连。⏎⏎电脑会断开一次。终端里的 Agent 会继续运行，但助手正在写的回复会中断。名称、设置和历史记录都会保留。⏎⏎如果失败，Persona 会尝试恢复 SSH 连接。 | Persona 会通过现在的 SSH 连接安装 Persona Link，之后电脑会自己连上 Persona 服务器，在任何网络里都能连。⏎⏎电脑会断开一次。终端里的 Agent 会继续运行，但助手正在写的回复会中断。名称、设置和历史记录都会保留。⏎⏎如果失败，Persona 会尝试恢复 SSH 连接。 |
|  |  | ja | Personaが現在のSSH接続を使ってPersona Linkをインストールします。以後、このコンピューターはどのネットワークからでも自分でハブに接続します。⏎⏎一度切断されます。ターミナルのエージェントはそのまま動きますが、アシスタントが書いている返信は止まります。名前、設定、履歴は残ります。⏎⏎失敗した場合、PersonaはSSH接続への復旧を試みます。 | Personaが現在のSSH接続を使ってPersona Linkをインストールします。以後、このコンピューターはどのネットワークからでも自分で Persona サーバーに接続します。⏎⏎一度切断されます。ターミナルのエージェントはそのまま動きますが、アシスタントが書いている返信は止まります。名前、設定、履歴は残ります。⏎⏎失敗した場合、PersonaはSSH接続への復旧を試みます。 |
| `Persona Link tells the hub you're at this computer while it's unlocked and in use. This stops when you lock the computer or quit Persona Link.` | Settings › desktop presence footer (Settings/DesktopPresence.swift:78) | en | Persona Link tells the hub you're at this computer while it's unlocked and in use. This stops when you lock the computer or quit Persona Link. | Persona Link tells the Persona server you're at this computer while it's unlocked and in use. This stops when you lock the computer or quit Persona Link. |
|  |  | zh-Hans | 这台电脑解锁且你在用时，Persona Link 会告诉 hub 你在电脑前。锁定电脑或退出 Persona Link 后停止。 | 这台电脑解锁且你在用时，Persona Link 会告诉 Persona 服务器你在电脑前。锁定电脑或退出 Persona Link 后停止。 |
|  |  | ja | このコンピューターのロックが解除され使用中の間、Persona Link はあなたがこのコンピューターの前にいることを hub に伝えます。コンピューターをロックするか Persona Link を終了すると止まります。 | このコンピューターのロックが解除され使用中の間、Persona Link はあなたがこのコンピューターの前にいることを Persona サーバーに伝えます。コンピューターをロックするか Persona Link を終了すると止まります。 |
| `Persona on Apple Watch connects to the hub directly using your iPhone's pairing. If the watch shows “Not Paired”, tap here, or tap “Sync from iPhone” on the watch.` | Settings home, Apple Watch row footer (Settings/SettingsHomeSections.swift:87) | en | Persona on Apple Watch connects to the hub directly using your iPhone's pairing. If the watch shows “Not Paired”, tap here, or tap “Sync from iPhone” on the watch. | Persona on Apple Watch connects to the Persona server directly using your iPhone's pairing. If the watch shows “Not Paired”, tap here, or tap “Sync from iPhone” on the watch. |
|  |  | zh-Hans | 手表上的 Persona 用 iPhone 的配对信息直接连 hub；手表显示「未配对」时点这里，或在手表上点「从 iPhone 同步」。 | 手表上的 Persona 用 iPhone 的配对信息直接连 Persona 服务器；手表显示「未配对」时点这里，或在手表上点「从 iPhone 同步」。 |
|  |  | ja | Apple WatchのPersonaはiPhoneのペアリング情報で直接ハブに接続します。Apple Watchに「未ペアリング」と表示されたら、ここをタップするか、Apple Watchで「iPhoneから同期」をタップしてください。 | Apple WatchのPersonaはiPhoneのペアリング情報で直接 Persona サーバーに接続します。Apple Watchに「未ペアリング」と表示されたら、ここをタップするか、Apple Watchで「iPhoneから同期」をタップしてください。 |
| `Persona on this computer isn't from the same deploy as the hub` | Machines list, computer deploy status (Machines/MachinesView.swift:727) | en | Persona on this computer isn't from the same deploy as the hub | Persona on this computer isn't from the same deploy as the Persona server |
|  |  | zh-Hans | 这台电脑上的 Persona 和 hub 不是同一次部署 | 这台电脑上的 Persona 和 Persona 服务器不是同一次部署 |
|  |  | ja | このコンピューターのPersonaはハブと異なるデプロイです | このコンピューターのPersonaは Persona サーバーと異なるデプロイです |
| `Persona stops using this proxy to reach the hub.` | local proxy remove confirmation (Settings/LocalProxyView.swift:152) | en | Persona stops using this proxy to reach the hub. | Persona stops using this proxy to reach the Persona server. |
|  |  | zh-Hans | Persona 将不再经这个代理连 hub。 | Persona 将不再经这个代理连 Persona 服务器。 |
|  |  | ja | Personaはこのプロキシを使ってハブに接続しなくなります。 | Personaはこのプロキシを使って Persona サーバーに接続しなくなります。 |
| `Persona tries again the next time it opens. If it keeps failing, give the hub its own APNs key (apns.json).` | Settings › Notifications push status advice (App/PushHealth.swift:161) | en | Persona tries again the next time it opens. If it keeps failing, give the hub its own APNs key (apns.json). | Persona tries again the next time it opens. If it keeps failing, give the Persona server its own APNs key (apns.json). |
|  |  | zh-Hans | 下次打开 Persona 会再试。一直失败就给 hub 配上自己的 APNs key（apns.json）。 | 下次打开 Persona 会再试。一直失败就给 Persona 服务器配上自己的 APNs key（apns.json）。 |
|  |  | ja | 次に Persona を開いたときにまた試します。失敗が続く場合は hub に APNs キー（apns.json）を設定してください。 | 次に Persona を開いたときにまた試します。失敗が続く場合は Persona サーバーに APNs キー（apns.json）を設定してください。 |
| `Persona, the Inbox, and hub settings use this group.` | Hub Connection page, group footer (Settings/HubsView.swift:232) | en | Persona, the Inbox, and hub settings use this group. | Persona, the Inbox, and Persona server settings use this group. |
|  |  | zh-Hans | Persona、收件箱和 hub 相关的设置用这一组。 | Persona、收件箱和 Persona 服务器相关的设置用这一组。 |
|  |  | ja | Persona、受信トレイ、ハブ関連の設定はこのグループを使います。 | Persona、受信トレイ、Persona サーバー関連の設定はこのグループを使います。 |
| `Phone control is turned off on the hub machine, so your computers can't operate this iPhone. Your phone data settings stay as they are.` | phone control module notice (App/PhoneExtraModule.swift:38) | en | Phone control is turned off on the hub machine, so your computers can't operate this iPhone. Your phone data settings stay as they are. | Phone control is turned off on the computer running the Persona server, so your computers can't operate this iPhone. Your phone data settings stay as they are. |
|  |  | zh-Hans | hub 所在的机器上已关闭手机操控功能，所以你的电脑无法操作这台 iPhone。手机数据的设置保持不变。 | 运行 Persona 服务器的电脑上已关闭手机操控功能，所以你的电脑无法操作这台 iPhone。手机数据的设置保持不变。 |
|  |  | ja | ハブのマシンで電話操作機能がオフになっているため、お使いのコンピュータからこの iPhone を操作することはできません。電話のデータの設定はそのまま残ります。 | Persona サーバーを動かしているコンピューターで電話操作機能がオフになっているため、お使いのコンピューターからこの iPhone を操作することはできません。電話のデータの設定はそのまま残ります。 |
| `Reached %@ through the proxy, but it doesn't look like a hub (/api/v1/health didn't answer properly). Check the hub's address and port.` | local proxy test error (App/LocalProxies.swift:462) | en | Reached %1$@ through the proxy, but it doesn't look like a hub (/api/v1/health didn't answer properly). Check the hub's address and port. | Reached %1$@ through the proxy, but it doesn't look like a Persona server (/api/v1/health didn't answer properly). Check the Persona server's address and port. |
|  |  | zh-Hans | 经代理连上了 %1$@，但它不像 hub（/api/v1/health 没有正常应答）。检查 hub 的地址和端口。 | 经代理连上了 %1$@，但它不像 Persona 服务器（/api/v1/health 没有正常应答）。检查 Persona 服务器的地址和端口。 |
|  |  | ja | プロキシ経由で%1$@に接続しましたが、ハブではないようです（/api/v1/healthが正しく応答しません）。ハブのアドレスとポートを確認してください。 | プロキシ経由で%1$@に接続しましたが、Persona サーバーではないようです（/api/v1/healthが正しく応答しません）。Persona サーバーのアドレスとポートを確認してください。 |
| `Reached %@, but it doesn't look like a hub (/api/v1/health didn't answer properly)` | in-app tunnel test error (App/InAppTunnels.swift:227) | en | Reached %1$@, but it doesn't look like a hub (/api/v1/health didn't answer properly) | Reached %1$@, but it doesn't look like a Persona server (/api/v1/health didn't answer properly) |
|  |  | zh-Hans | 连上了 %1$@，但它不像 hub（/api/v1/health 没有正常应答） | 连上了 %1$@，但它不像 Persona 服务器（/api/v1/health 没有正常应答） |
|  |  | ja | %1$@ に接続しましたが、hub ではないようです（/api/v1/health が正しく応答しません） | %1$@ に接続しましたが、Persona サーバーではないようです（/api/v1/health が正しく応答しません） |
| `Reached the hub through the tunnel` | in-app tunnel test success toast (Settings/InAppTunnelView.swift:181) | en | Reached the hub through the tunnel | Reached the Persona server through the tunnel |
|  |  | zh-Hans | 经隧道连上了 hub | 经隧道连上了 Persona 服务器 |
|  |  | ja | トンネル経由で hub に接続しました | トンネル経由で Persona サーバーに接続しました |
| `Reads this computer's ~/.zshrc, finds lines like alias x=\"K=V … claude\", and turns them into providers by gateway and key. Keys only pass through the hub and are stored encrypted.` | provider wizard › import from ~/.zshrc footer (Settings/ProviderWizardView.swift:1146) | en | Reads this computer's ~/.zshrc, finds lines like alias x=\"K=V … claude\", and turns them into providers by gateway and key. Keys only pass through the hub and are stored encrypted. | Reads this computer's ~/.zshrc, finds lines like alias x=\"K=V … claude\", and turns them into providers by gateway and key. Keys only pass through the Persona server and are stored encrypted. |
|  |  | zh-Hans | 读这台电脑的 ~/.zshrc，找出形如 alias x="K=V … claude" 的行，按网关和 Key 合成供应商。Key 只在 hub 里转手，加密保存。 | 读这台电脑的 ~/.zshrc，找出形如 alias x="K=V … claude" 的行，按网关和 Key 合成供应商。Key 只在 Persona 服务器里转手，加密保存。 |
|  |  | ja | このコンピューターの~/.zshrcを読み、alias x=\"K=V … claude\"の形の行を探して、ゲートウェイとKeyごとにプロバイダーにまとめます。Keyはハブを経由するだけで、暗号化して保存されます。 | このコンピューターの~/.zshrcを読み、alias x=\"K=V … claude\"の形の行を探して、ゲートウェイとKeyごとにプロバイダーにまとめます。Keyは Persona サーバーを経由するだけで、暗号化して保存されます。 |
| `Realtime voice isn’t on for the hub yet` | voice unavailable note title (Voice/VoiceNotes.swift:59) | en | Realtime voice isn’t on for the hub yet | Realtime voice isn’t on for the Persona server yet |
|  |  | zh-Hans | hub 上还没开实时语音 | Persona 服务器上还没开实时语音 |
|  |  | ja | ハブでリアルタイム音声がまだ有効になっていません | Persona サーバーでリアルタイム音声がまだ有効になっていません |
| `Received an unexpected response from the hub. [Tasks Kernel]` | Tasks error (Features/TasksKernel/TasksKernelFormatting.swift:418) | en | Received an unexpected response from the hub. | Received an unexpected response from the Persona server. |
|  |  | zh-Hans | Hub 返回了意外的响应。 | Persona 服务器返回了意外的响应。 |
|  |  | ja | ハブから予期しない応答を受信しました。 | Persona サーバーから予期しない応答を受信しました。 |
| `Recording sync couldn't finish. Try again after checking the hub's diagnostics.` | meeting page sync problem (Recording/MeetingPageBar.swift:194, RecordingSync.swift:870) | en | Recording sync couldn't finish. Try again after checking the hub's diagnostics. | Recording sync couldn't finish. Try again after checking the Persona server's diagnostics. |
|  |  | zh-Hans | 录音未能完成同步。请检查 hub 的诊断信息后重试。 | 录音未能完成同步。请检查 Persona 服务器的诊断信息后重试。 |
|  |  | ja | 録音の同期を完了できませんでした。ハブの診断情報を確認してから再試行してください。 | 録音の同期を完了できませんでした。Persona サーバーの診断情報を確認してから再試行してください。 |
| `Recording sync isn't supported by this hub. Update the hub, then reopen the app to retry.` | meeting page sync problem (Recording/RecordingSync.swift:866) | en | Recording sync isn't supported by this hub. Update the hub, then reopen the app to retry. | Recording sync isn't supported by this Persona server. Update the Persona server, then reopen the app to retry. |
|  |  | zh-Hans | 此 hub 尚不支持录音同步。请更新 hub，再重新打开 App 重试。 | 此 Persona 服务器尚不支持录音同步。请更新 Persona 服务器，再重新打开 App 重试。 |
|  |  | ja | このハブは録音の同期に対応していません。ハブを更新してからアプリを開き直して再試行してください。 | この Persona サーバーは録音の同期に対応していません。Persona サーバーを更新してからアプリを開き直して再試行してください。 |
| `Records all the sound around you, other people included, so ask them first. Your iPhone turns it into text for your hub's recap of your day; the audio stays on your watch and iPhone and is deleted within 7 days.` | Apple Watch all-day recording consent (PersonaWatch/WatchAllDayView.swift:185) | en | Records all the sound around you, other people included, so ask them first. Your iPhone turns it into text for your hub's recap of your day; the audio stays on your watch and iPhone and is deleted within 7 days. | Records all the sound around you, other people included, so ask them first. Your iPhone turns it into text for your Persona server's recap of your day; the audio stays on your watch and iPhone and is deleted within 7 days. |
|  |  | zh-Hans | 会录下你身边的所有声音，包括其他人说的话，所以请先征得他们同意。iPhone 会把它转成文字，供 hub 写出当日回顾；音频只留在你的手表和 iPhone 上，7 天内删除。 | 会录下你身边的所有声音，包括其他人说的话，所以请先征得他们同意。iPhone 会把它转成文字，供 Persona 服务器写出当日回顾；音频只留在你的手表和 iPhone 上，7 天内删除。 |
|  |  | ja | 周りのすべての音を、他の人の声も含めて録音します。先に相手の同意を得てください。iPhoneがテキストにし、ハブがそこから1日のまとめを作成します。音声はApple WatchとiPhoneにだけ保存され、7日以内に削除されます。 | 周りのすべての音を、他の人の声も含めて録音します。先に相手の同意を得てください。iPhoneがテキストにし、Persona サーバーがそこから1日のまとめを作成します。音声はApple WatchとiPhoneにだけ保存され、7日以内に削除されます。 |
| `Registered with the push relay; the hub hasn't said which way it pushes.` | Settings › Notifications push status reason (App/PushHealth.swift:192) | en | Registered with the push relay; the hub hasn't said which way it pushes. | Registered with the push relay; the Persona server hasn't said which way it pushes. |
|  |  | zh-Hans | 已在推送中继登记；hub 没说推送走哪条路。 | 已在推送中继登记；Persona 服务器没说推送走哪条路。 |
|  |  | ja | プッシュ中継に登録済み。hub はプッシュの経路を返していません。 | プッシュ中継に登録済み。Persona サーバーはプッシュの経路を返していません。 |
| `Remove the time zone prefix. Scheduled tasks always use your hub's time zone.` | schedule editor validation (Features/NavigationSchedules/CronScheduleEditorModel.swift:150) | en | Remove the time zone prefix. Scheduled tasks always use your hub's time zone. | Remove the time zone prefix. Scheduled tasks always use your Persona server's time zone. |
|  |  | zh-Hans | 请去掉时区前缀。定时任务始终使用 Hub 的时区。 | 请去掉时区前缀。定时任务始终使用 Persona 服务器的时区。 |
|  |  | ja | タイムゾーン指定を削除してください。定時タスクは常にハブのタイムゾーンを使用します。 | タイムゾーン指定を削除してください。定時タスクは常に Persona サーバーのタイムゾーンを使用します。 |
| `Removed %@. Restart the hub to finish removing it from the list.` | computer removal result (Machines/MachineRemovalView.swift:26) | en | Removed %@. Restart the hub to finish removing it from the list. | Removed %@. Restart the Persona server to finish removing it from the list. |
|  |  | zh-Hans | 已移除 %@，重启中心后将从列表彻底消失。 | 已移除 %@，重启 Persona 服务器后将从列表彻底消失。 |
|  |  | ja | %@ を削除しました。一覧から完全に消すにはハブを再起動してください。 | %@ を削除しました。一覧から完全に消すには Persona サーバーを再起動してください。 |
| `Round trip to the hub %lld ms` | live screen connection-stats overlay, user toggled (Modules/ScreenShare/ScreenVideoUI.swift:223) | en | Round trip to the hub %lld ms | Round trip to the Persona server %lld ms |
|  |  | zh-Hans | 到 hub 往返 %lld ms | 到 Persona 服务器往返 %lld ms |
|  |  | ja | ハブまでの往復 %lld ms | Persona サーバーまでの往復 %lld ms |
| `Run an action contributed by an extension on the selected hub.` | Shortcuts action description (Shared/RunExtensionActionIntent.swift:45) | en | Run an action contributed by an extension on the selected hub. | Run an action contributed by an extension on the selected Persona server. |
|  |  | zh-Hans | 运行所选 hub 上扩展提供的操作。 | 运行所选 Persona 服务器上扩展提供的操作。 |
|  |  | ja | 選択したハブの拡張が提供するアクションを実行します。 | 選択した Persona サーバーの拡張が提供するアクションを実行します。 |
| `Runs when its Cron schedule matches, in your hub's time zone.` | Assistant proactive › Cron schedule footer (Settings/AssistantProactiveViews.swift:971) | en | Runs when its Cron schedule matches, in your hub's time zone. | Runs when its Cron schedule matches, in your Persona server's time zone. |
|  |  | zh-Hans | 按 Cron 计划在 Hub 所在时区自动运行。 | 按 Cron 计划在 Persona 服务器所在时区自动运行。 |
|  |  | ja | ハブのタイムゾーンで Cron スケジュールに一致したときに実行されます。 | Persona サーバーのタイムゾーンで Cron スケジュールに一致したときに実行されます。 |
| `Scan the QR code shown when the hub was set up, or the one from Devices › Connect a new device in Settings on a connected device (under Advanced › Devices & Pairing on Apple, or Advanced on Web).` | pairing sheet QR scanner footer (Settings/SettingsView.swift:1216) | en | Scan the QR code shown when the hub was set up, or the one from Devices › Connect a new device in Settings on a connected device (under Advanced › Devices & Pairing on Apple, or Advanced on Web). | Scan the QR code shown when the Persona server was set up, or the one from Devices › Connect a new device in Settings on a connected device (under Devices & Persona Server › Devices & Pairing on Apple, or directly in Settings on the web). |
|  |  | zh-Hans | 扫 hub 装好时屏幕上的二维码，或已连接设备设置里「设备 › 连接新设备」出的码（Apple 设备在「高级 › 设备与配对 › 设备」，网页端在「高级 › 设备」，Android 在「设备」）。 | 扫 Persona 服务器装好时屏幕上的二维码，或已连接设备设置里「设备 › 连接新设备」出的码（Apple 设备在「设备与 Persona 服务器 › 设备与配对 › 设备」，网页端在「设备」，Android 在「设备」）。 |
|  |  | ja | hub のセットアップ時に表示された QR コード、または接続済みデバイスの設定の「デバイス › 新しいデバイスを接続」（Apple デバイスでは「詳細設定 › デバイスとペアリング › デバイス」、Web では「詳細 › デバイス」、Android では「デバイス」）のコードを読み取ってください。 | Persona サーバーのセットアップ時に表示された QR コード、または接続済みデバイスの設定の「デバイス › 新しいデバイスを接続」（Apple デバイスでは「デバイスと Persona サーバー › デバイスとペアリング › デバイス」、Web では「デバイス」、Android では「デバイス」）のコードを読み取ってください。 |
| `Scan to connect a hub` | welcome screen pair button (Settings/SettingsView.swift:1010) | en | Scan to connect a hub | Scan to connect a Persona server |
|  |  | zh-Hans | 扫码连接 hub | 扫码连接 Persona 服务器 |
|  |  | ja | QR コードで hub に接続 | QR コードで Persona サーバーに接続 |
| `Scan with %@; whoever scans becomes this channel's owner. The sign-in is stored encrypted on the hub and deleted when you unbind.` | Settings › channels QR sign-in footer (Settings/ChannelsViews.swift:310) | en | Scan with %1$@; whoever scans becomes this channel's owner. The sign-in is stored encrypted on the hub and deleted when you unbind. | Scan with %1$@; whoever scans becomes this channel's owner. The sign-in is stored encrypted on the Persona server and deleted when you unbind. |
|  |  | zh-Hans | 用%1$@扫码，扫码的人就是这个渠道的主人；登录状态加密存在 hub 上，解除绑定时删掉。 | 用%1$@扫码，扫码的人就是这个渠道的主人；登录状态加密存在 Persona 服务器上，解除绑定时删掉。 |
|  |  | ja | %1$@でスキャンします。スキャンした人がこのチャネルの所有者になります。ログイン状態は暗号化してハブに保存され、紐づけ解除時に削除されます。 | %1$@でスキャンします。スキャンした人がこのチャネルの所有者になります。ログイン状態は暗号化して Persona サーバーに保存され、紐づけ解除時に削除されます。 |
| `Secrets are stored encrypted on the hub and given only to this extension. Once saved they aren't shown again; you can only replace or clear them.` | extension settings secrets footer (Settings/ExtensionsViews.swift:627) | en | Secrets are stored encrypted on the hub and given only to this extension. Once saved they aren't shown again; you can only replace or clear them. | Secrets are stored encrypted on the Persona server and given only to this extension. Once saved they aren't shown again; you can only replace or clear them. |
|  |  | zh-Hans | 密钥加密存在 hub 上，只交给这个扩展；存好后不再显示，只能换新的或清除。 | 密钥加密存在 Persona 服务器上，只交给这个扩展；存好后不再显示，只能换新的或清除。 |
|  |  | ja | シークレットは暗号化してハブに保存され、この拡張機能にのみ渡されます。保存後は表示されず、置き換えるか消去することしかできません。 | シークレットは暗号化して Persona サーバーに保存され、この拡張機能にのみ渡されます。保存後は表示されず、置き換えるか消去することしかできません。 |
| `Sending the missing audio to the hub…` | meeting transcription upload status (Recording/MeetingTranscriptionViews.swift:184) | en | Sending the missing audio to the hub… | Sending the missing audio to the Persona server… |
|  |  | zh-Hans | 正在把缺少的音频发给 hub… | 正在把缺少的音频发给 Persona 服务器… |
|  |  | ja | 足りない音声をハブに送っています… | 足りない音声を Persona サーバーに送っています… |
| `Set in the hub's configuration file. [Sharing Site]` | Settings › sharing site source (Settings/SharingSiteSettingsView.swift:406) | en | Set in the hub's configuration file. | Set in the Persona server's configuration file. |
|  |  | zh-Hans | 在 Hub 配置文件中设置。 | 在 Persona 服务器配置文件中设置。 |
|  |  | ja | ハブの設定ファイルで指定されています。 | Persona サーバーの設定ファイルで指定されています。 |
| `Setting up the hub shows a QR code; or, on a device that's already connected, open Devices in Settings (under Advanced › Devices & Pairing on Apple, or Advanced on Web) and choose Connect a new device.` | welcome screen pair hint (Settings/SettingsView.swift:1012) | en | Setting up the hub shows a QR code; or, on a device that's already connected, open Devices in Settings (under Advanced › Devices & Pairing on Apple, or Advanced on Web) and choose Connect a new device. | Setting up the Persona server shows a QR code; or, on a device that's already connected, open Devices in Settings (under Devices & Persona Server › Devices & Pairing on Apple, or directly in Settings on the web) and choose Connect a new device. |
|  |  | zh-Hans | 装好 hub 时屏幕上会出二维码；也可以在已连接的设备上打开设置中的设备页（Apple 设备在「高级 › 设备与配对 › 设备」，网页端在「高级 › 设备」，Android 在「设备」），选择「连接新设备」。 | 装好 Persona 服务器时屏幕上会出二维码；也可以在已连接的设备上打开设置中的设备页（Apple 设备在「设备与 Persona 服务器 › 设备与配对 › 设备」，网页端在「设备」，Android 在「设备」），选择「连接新设备」。 |
|  |  | ja | hub をセットアップすると画面に QR コードが出ます。接続済みのデバイスで設定からデバイスを開き（Apple デバイスでは「詳細設定 › デバイスとペアリング › デバイス」、Web では「詳細 › デバイス」、Android では「デバイス」）、「新しいデバイスを接続」を選ぶこともできます。 | Persona サーバーをセットアップすると画面に QR コードが出ます。接続済みのデバイスで設定からデバイスを開き（Apple デバイスでは「デバイスと Persona サーバー › デバイスとペアリング › デバイス」、Web では「デバイス」、Android では「デバイス」）、「新しいデバイスを接続」を選ぶこともできます。 |
| `Shared conversation links open on this address. By default, Persona uses your hub's address. [Sharing Site]` | Settings › sharing site footer (Settings/SharingSiteSettingsView.swift:260) | en | Shared conversation links open on this address. By default, Persona uses your hub's address. | Shared conversation links open on this address. By default, Persona uses your Persona server's address. |
|  |  | zh-Hans | 对话分享链接将通过此地址打开。Persona 默认直接使用你的 Hub 地址。 | 对话分享链接将通过此地址打开。Persona 默认直接使用你的 Persona 服务器地址。 |
|  |  | ja | 共有された会話リンクはこのアドレスで開きます。デフォルトではハブのアドレスを使用します。 | 共有された会話リンクはこのアドレスで開きます。デフォルトでは Persona サーバーのアドレスを使用します。 |
| `Sharing isn't available right now. Persona couldn't reach the part of the hub that makes links. [Agent Sharing]` | agent sharing guidance (Features/AgentSharing/AgentSharingGuidance.swift:236) | en | Sharing isn't available right now. Persona couldn't reach the part of the hub that makes links. | Sharing isn't available right now. Persona couldn't reach the part of the Persona server that makes links. |
|  |  | zh-Hans | 暂时无法分享，Persona 无法连接到 Hub 上生成链接的服务。 | 暂时无法分享，Persona 无法连接到 Persona 服务器上生成链接的服务。 |
|  |  | ja | 現在共有を利用できません。リンクを作成するハブの機能に接続できませんでした。 | 現在共有を利用できません。リンクを作成する Persona サーバーの機能に接続できませんでした。 |
| `Sharing isn't available yet for computers connected through another hub. [Agent Sharing]` | agent sharing guidance (Features/AgentSharing/AgentSharingGuidance.swift:102, 214) | en | Sharing isn't available yet for computers connected through another hub. | Sharing isn't available yet for computers connected through another Persona server. |
|  |  | zh-Hans | 通过其他 hub 连接的电脑暂不支持分享。 | 通过其他 Persona 服务器连接的电脑暂不支持分享。 |
|  |  | ja | 別のハブ経由で接続されたコンピューターはまだ共有に対応していません。 | 別の Persona サーバー経由で接続されたコンピューターはまだ共有に対応していません。 |
| `Sharing links are off because this hub only works on your private network. [Agent Sharing]` | agent sharing guidance (Features/AgentSharing/AgentSharingGuidance.swift:133) | en | Sharing links are off because this hub only works on your private network. | Sharing links are off because this Persona server only works on your private network. |
|  |  | zh-Hans | 由于此 Hub 仅在你的私网中运行，分享链接功能已关闭。 | 由于此 Persona 服务器仅在你的私网中运行，分享链接功能已关闭。 |
|  |  | ja | このハブはプライベートネットワーク専用のため、共有リンクは無効になっています。 | この Persona サーバーはプライベートネットワーク専用のため、共有リンクは無効になっています。 |
| `Sharing links need a public internet address that reaches this hub. [Agent Sharing]` | agent sharing sheet (Features/AgentSharing/AgentSharingComponents.swift:501) | en | Sharing links need a public internet address that reaches this hub. | Sharing links need a public internet address that reaches this Persona server. |
|  |  | zh-Hans | 分享链接需要一个能访问此 Hub 的公网地址。 | 分享链接需要一个能访问此 Persona 服务器的公网地址。 |
|  |  | ja | 共有リンクには、このハブに到達できる公開インターネットアドレスが必要です。 | 共有リンクには、この Persona サーバーに到達できる公開インターネットアドレスが必要です。 |
| `Sharing needs an internet address that reaches this hub. [Agent Sharing]` | agent sharing guidance (Features/AgentSharing/AgentSharingGuidance.swift:226) | en | Sharing needs an internet address that reaches this hub. | Sharing needs an internet address that reaches this Persona server. |
|  |  | zh-Hans | 分享需要一个可访问此 Hub 的公网地址。 | 分享需要一个可访问此 Persona 服务器的公网地址。 |
|  |  | ja | 共有には、このハブに到達できるインターネットアドレスが必要です。 | 共有には、この Persona サーバーに到達できるインターネットアドレスが必要です。 |
| `Show a read-only widget from a paired hub extension.` | widget gallery / widget configuration description (Shared/ExtensionSystemWidget.swift:7, 93) | en | Show a read-only widget from a paired hub extension. | Show a read-only widget from an extension on a paired Persona server. |
|  |  | zh-Hans | 显示已配对 hub 上扩展提供的只读小组件。 | 显示已配对 Persona 服务器上扩展提供的只读小组件。 |
|  |  | ja | ペアリング済みハブの拡張から読み取り専用ウィジェットを表示します。 | ペアリング済み Persona サーバーの拡張から読み取り専用ウィジェットを表示します。 |
| `Signed in, but the server couldn't open a forward to %@ (%@). Check the tunnel target, that the hub is on that port, and that the permitopen address in authorized_keys matches this one.` | SSH tunnel test error (Settings/SSHTunnelView.swift:373) | en | Signed in, but the server couldn't open a forward to %1$@ (%2$@). Check the tunnel target, that the hub is on that port, and that the permitopen address in authorized_keys matches this one. | Signed in, but the server couldn't open a forward to %1$@ (%2$@). Check the tunnel target, that the Persona server is on that port, and that the permitopen address in authorized_keys matches this one. |
|  |  | zh-Hans | 登录成功，但服务器打不开到 %1$@ 的转发（%2$@）。检查隧道目标、hub 是否在这个端口上，以及 authorized_keys 里 permitopen 的地址和这里一致。 | 登录成功，但服务器打不开到 %1$@ 的转发（%2$@）。检查隧道目标、Persona 服务器是否在这个端口上，以及 authorized_keys 里 permitopen 的地址和这里一致。 |
|  |  | ja | ログインしましたが、サーバーが%1$@への転送を開けませんでした（%2$@）。トンネルの宛先、ハブがそのポートで動いているか、authorized_keysのpermitopenのアドレスがここと一致しているかを確認してください。 | ログインしましたが、サーバーが%1$@への転送を開けませんでした（%2$@）。トンネルの宛先、Persona サーバーがそのポートで動いているか、authorized_keysのpermitopenのアドレスがここと一致しているかを確認してください。 |
| `Some workouts were skipped because the hub couldn't accept their data. Later workouts are still reported.` | workout reports status (PhoneTools/WorkoutReports.swift:154) | en | Some workouts were skipped because the hub couldn't accept their data. Later workouts are still reported. | Some workouts were skipped because the Persona server couldn't accept their data. Later workouts are still reported. |
|  |  | zh-Hans | 部分运动的数据未被 hub 接受，已跳过；之后的运动仍会生成报告。 | 部分运动的数据未被 Persona 服务器接受，已跳过；之后的运动仍会生成报告。 |
|  |  | ja | hub がデータを受け付けなかったため、一部のワークアウトをスキップしました。以降のワークアウトは引き続きレポートされます。 | Persona サーバーがデータを受け付けなかったため、一部のワークアウトをスキップしました。以降のワークアウトは引き続きレポートされます。 |
| `Space Persona uses on this phone. Caches can all be fetched again from the hub: after clearing, chats and images download again when you open them.` | Settings › Storage footer (Settings/StorageView.swift:217) | en | Space Persona uses on this phone. Caches can all be fetched again from the hub: after clearing, chats and images download again when you open them. | Space Persona uses on this phone. Caches can all be fetched again from the Persona server: after clearing, chats and images download again when you open them. |
|  |  | zh-Hans | Persona 在这台手机上占用的空间。缓存都能从 hub 重新取回：清除后，打开对话、看图片时会重新下载。 | Persona 在这台手机上占用的空间。缓存都能从 Persona 服务器重新取回：清除后，打开对话、看图片时会重新下载。 |
|  |  | ja | PersonaがこのiPhoneで使用している容量です。キャッシュはすべてハブから再取得できます。消去後は、チャットを開いたり画像を見たりするときに再ダウンロードされます。 | PersonaがこのiPhoneで使用している容量です。キャッシュはすべて Persona サーバーから再取得できます。消去後は、チャットを開いたり画像を見たりするときに再ダウンロードされます。 |
| `Starts recording a meeting in Persona, named after the calendar event happening now. Audio stays on this device, except while Talk is on: what is said then goes to the voice service. If you set meetings to be transcribed on the hub, the meeting's audio, Talk included, goes through your hub to its speech service, and the hub deletes it once the minutes are written. The transcript goes to Knowledge.` | Shortcuts / Control description for meeting recording (LiveActivity/RecordingIntents.swift:17) | en | Starts recording a meeting in Persona, named after the calendar event happening now. Audio stays on this device, except while Talk is on: what is said then goes to the voice service. If you set meetings to be transcribed on the hub, the meeting's audio, Talk included, goes through your hub to its speech service, and the hub deletes it once the minutes are written. The transcript goes to Knowledge. | Starts recording a meeting in Persona, named after the calendar event happening now. Audio stays on this device, except while Talk is on: what is said then goes to the voice service. If you set meetings to be transcribed on the Persona server, the meeting's audio, Talk included, goes through your server to its speech service, and the server deletes it once the minutes are written. The transcript goes to Knowledge. |
|  |  | zh-Hans | 在 Persona 中开始会议录音，以日历里正在进行的会议命名。音频保留在这台设备上，只有“说话”打开时例外：那时说的内容会发送到语音服务。如果你设置了在 hub 上转写会议，会议的音频（包括“说话”）会经你的 hub 发送到它的语音服务，会议纪要写好后 hub 就删除这段音频。转写文字进入知识库。 | 在 Persona 中开始会议录音，以日历里正在进行的会议命名。音频保留在这台设备上，只有“说话”打开时例外：那时说的内容会发送到语音服务。如果你设置了在 Persona 服务器上转写会议，会议的音频（包括“说话”）会经你的服务器发送到它的语音服务，会议纪要写好后服务器就删除这段音频。转写文字进入知识库。 |
|  |  | ja | Personaで会議の録音を始め、カレンダーで進行中の予定の名前を付けます。音声はこのデバイスに残ります。ただし「話す」がオンの間は例外で、そのときに話された内容は音声サービスに送られます。会議をハブで文字起こしする設定にした場合は、会議の音声（「話す」を含む）がハブ経由でその音声サービスに送られ、議事録ができるとハブが削除します。文字起こしはナレッジに入ります。 | Personaで会議の録音を始め、カレンダーで進行中の予定の名前を付けます。音声はこのデバイスに残ります。ただし「話す」がオンの間は例外で、そのときに話された内容は音声サービスに送られます。会議を Persona サーバーで文字起こしする設定にした場合は、会議の音声（「話す」を含む）がサーバー経由でその音声サービスに送られ、議事録ができるとサーバーが削除します。文字起こしはナレッジに入ります。 |
| `Stored on Hub` | hidden Dynamic Island diagnostics screen, row label (Settings/IslandDiagnosticsView.swift:111) | en | Stored on Hub | Stored on the Persona Server |
|  |  | zh-Hans | hub 记下的 | Persona 服务器记下的 |
|  |  | ja | ハブの記録 | Persona サーバーの記録 |
| `Stored on the hub and given only to this extension.` | extension settings secret row (Settings/ExtensionsViews.swift:1219) | en | Stored on the hub and given only to this extension. | Stored on the Persona server and given only to this extension. |
|  |  | zh-Hans | 存在 hub 上，只交给这个扩展。 | 存在 Persona 服务器上，只交给这个扩展。 |
|  |  | ja | ハブに保存され、この拡張機能にのみ渡されます。 | Persona サーバーに保存され、この拡張機能にのみ渡されます。 |
| `Switched to Persona Link. This computer now connects to the hub by itself.` | computer page › switch to Persona Link result (Machines/LinkSwitchView.swift:106) | en | Switched to Persona Link. This computer now connects to the hub by itself. | Switched to Persona Link. This computer now connects to the Persona server by itself. |
|  |  | zh-Hans | 已切换到 Persona Link。这台电脑现在会自己连上 hub。 | 已切换到 Persona Link。这台电脑现在会自己连上 Persona 服务器。 |
|  |  | ja | Persona Linkに切り替えました。このコンピューターは自分でハブに接続するようになりました。 | Persona Linkに切り替えました。このコンピューターは自分で Persona サーバーに接続するようになりました。 |
| `That device can no longer connect to the hub.` | local notification body after revoking a device (App/PairReceiptActions.swift:163) | en | That device can no longer connect to the hub. | That device can no longer connect to the Persona server. |
|  |  | zh-Hans | 那台设备不能再连接 hub 了。 | 那台设备不能再连接 Persona 服务器了。 |
|  |  | ja | そのデバイスはもう hub に接続できません。 | そのデバイスはもう Persona サーバーに接続できません。 |
| `The API credentials and sign-in are stored encrypted on the hub; only the api_id is shown. Both are deleted when you sign out.` | Settings › connectors sign-in footer (Settings/ConnectorsViews.swift:88) | en | The API credentials and sign-in are stored encrypted on the hub; only the api_id is shown. Both are deleted when you sign out. | The API credentials and sign-in are stored encrypted on the Persona server; only the api_id is shown. Both are deleted when you sign out. |
|  |  | zh-Hans | API 凭据和登录状态加密存在 hub 上，只显示 api_id；退出登录时一起删掉。 | API 凭据和登录状态加密存在 Persona 服务器上，只显示 api_id；退出登录时一起删掉。 |
|  |  | ja | API認証情報とログイン状態は暗号化してハブに保存され、api_idのみ表示されます。ログアウトすると一緒に削除されます。 | API認証情報とログイン状態は暗号化して Persona サーバーに保存され、api_idのみ表示されます。ログアウトすると一緒に削除されます。 |
| `The API credentials and sign-in saved on the hub will be deleted, and this device's session with %@ will end too. You'll need to sign in again to use it.` | Settings › connectors sign-out confirmation (Settings/ConnectorsViews.swift:103) | en | The API credentials and sign-in saved on the hub will be deleted, and this device's session with %1$@ will end too. You'll need to sign in again to use it. | The API credentials and sign-in saved on the Persona server will be deleted, and this device's session with %1$@ will end too. You'll need to sign in again to use it. |
|  |  | zh-Hans | hub 上存的 API 凭据和登录状态都会删掉，%1$@ 那边这个设备会话也会结束。再用要重新登录。 | Persona 服务器上存的 API 凭据和登录状态都会删掉，%1$@ 那边这个设备会话也会结束。再用要重新登录。 |
|  |  | ja | ハブに保存されたAPI認証情報とログイン状態は削除され、%1$@側のこのデバイスのセッションも終了します。再度使うにはログインし直す必要があります。 | Persona サーバーに保存されたAPI認証情報とログイン状態は削除され、%1$@側のこのデバイスのセッションも終了します。再度使うにはログインし直す必要があります。 |
| `The App Secret is stored encrypted on the hub and won't be shown again.` | Settings › Lark bot credentials (Settings/FeishuBotView.swift:118) | en | The App Secret is stored encrypted on the hub and won't be shown again. | The App Secret is stored encrypted on the Persona server and won't be shown again. |
|  |  | zh-Hans | App Secret 加密存在 hub 上，不会再显示出来。 | App Secret 加密存在 Persona 服务器上，不会再显示出来。 |
|  |  | ja | App Secretは暗号化してハブに保存され、再表示されません。 | App Secretは暗号化して Persona サーバーに保存され、再表示されません。 |
| `The app stops sending it; a hub behind Cloudflare Access can't be reached without it.` | Cloudflare Access remove confirmation (Settings/CloudflareAccessView.swift:115) | en | The app stops sending it; a hub behind Cloudflare Access can't be reached without it. | The app stops sending it; a Persona server behind Cloudflare Access can't be reached without it. |
|  |  | zh-Hans | App 不再发送它；在 Cloudflare Access 后面的 hub 没有它就连不上。 | App 不再发送它；在 Cloudflare Access 后面的 Persona 服务器没有它就连不上。 |
|  |  | ja | アプリはこれを送信しなくなります。Cloudflare Access の背後にあるハブには、これがないと接続できません。 | アプリはこれを送信しなくなります。Cloudflare Access の背後にある Persona サーバーには、これがないと接続できません。 |
| `The assistant the hub runs itself can't be deleted` | Settings › assistants delete refusal (Settings/ManagersModel.swift:211) | en | The assistant the hub runs itself can't be deleted | The assistant the Persona server runs itself can't be deleted |
|  |  | zh-Hans | hub 自己运行的助手不能删除 | Persona 服务器自己运行的助手不能删除 |
|  |  | ja | ハブ自身が動かすアシスタントは削除できません | Persona サーバー自身が動かすアシスタントは削除できません |
| `The credentials and sign-in saved on the hub will be deleted, and you'll need to sign in again to use it. Access granted in the other service isn't revoked automatically; revoke it there if needed.` | Settings › connectors sign-out confirmation (Settings/ConnectorsViews.swift:104) | en | The credentials and sign-in saved on the hub will be deleted, and you'll need to sign in again to use it. Access granted in the other service isn't revoked automatically; revoke it there if needed. | The credentials and sign-in saved on the Persona server will be deleted, and you'll need to sign in again to use it. Access granted in the other service isn't revoked automatically; revoke it there if needed. |
|  |  | zh-Hans | hub 上存的凭据和登录状态会删掉，再用要重新登录。对方服务里的授权不会自动撤销，需要的话到那边撤销。 | Persona 服务器上存的凭据和登录状态会删掉，再用要重新登录。对方服务里的授权不会自动撤销，需要的话到那边撤销。 |
|  |  | ja | ハブに保存された認証情報とログイン状態は削除され、再度使うにはログインし直す必要があります。相手のサービス側の認可は自動では取り消されないため、必要に応じてそちらで取り消してください。 | Persona サーバーに保存された認証情報とログイン状態は削除され、再度使うにはログインし直す必要があります。相手のサービス側の認可は自動では取り消されないため、必要に応じてそちらで取り消してください。 |
| `The extension runs with the permissions listed in the preview and the hub's isolation settings. The package was verified against the market's checksum.` | extension market install preview (Settings/ExtensionMarketViews.swift:567) | en | The extension runs with the permissions listed in the preview and the hub's isolation settings. The package was verified against the market's checksum. | The extension runs with the permissions listed in the preview and the Persona server's isolation settings. The package was verified against the market's checksum. |
|  |  | zh-Hans | 扩展按预览列出的权限和 hub 的隔离配置运行。包已按市场给的校验和核对过。 | 扩展按预览列出的权限和 Persona 服务器的隔离配置运行。包已按市场给的校验和核对过。 |
|  |  | ja | 拡張機能はプレビューに記載された権限とハブの分離設定で実行されます。パッケージはマーケットのチェックサムで検証済みです。 | 拡張機能はプレビューに記載された権限と Persona サーバーの分離設定で実行されます。パッケージはマーケットのチェックサムで検証済みです。 |
| `The hub [mode change]` | chat mode-change line: who changed it (Chat/MessageViews.swift:1273) | en | The hub | The Persona server |
|  |  | zh-Hans | hub | Persona 服务器 |
|  |  | ja | ハブ | Persona サーバー |
| `The hub address isn't valid. [Integrations Error]` | integrations error (Features/Integrations/IntegrationsPresentation.swift:333) | en | The hub address isn't valid. | The Persona server address isn't valid. |
|  |  | zh-Hans | Hub 地址无效。 | Persona 服务器地址无效。 |
|  |  | ja | ハブのアドレスが無効です。 | Persona サーバーのアドレスが無効です。 |
| `The hub archives and condenses your Lark and email conversations, organizes them into projects, people, docs and meetings, and ranks them by importance and relevance.` | Knowledge empty state (Knowledge/KnowledgeView.swift:162) | en | The hub archives and condenses your Lark and email conversations, organizes them into projects, people, docs and meetings, and ranks them by importance and relevance. | The Persona server archives and condenses your Lark and email conversations, organizes them into projects, people, docs and meetings, and ranks them by importance and relevance. |
|  |  | zh-Hans | hub 会把飞书和邮件里的会话归档、压缩，自动整理出项目、人、文档和会议，并按重要级和相关性排好。 | Persona 服务器会把飞书和邮件里的会话归档、压缩，自动整理出项目、人、文档和会议，并按重要级和相关性排好。 |
|  |  | ja | ハブがLarkとメールの会話をアーカイブ・要約し、プロジェクト、人、ドキュメント、会議に自動で整理して、重要度と関連度で並べます。 | Persona サーバーがLarkとメールの会話をアーカイブ・要約し、プロジェクト、人、ドキュメント、会議に自動で整理して、重要度と関連度で並べます。 |
| `The hub at %@ treats connections through the proxy as coming from the internet and refuses plain HTTP from there. Enter the hub's address inside its LAN or VPN.` | local proxy test error (App/LocalProxies.swift:466) | en | The hub at %1$@ treats connections through the proxy as coming from the internet and refuses plain HTTP from there. Enter the hub's address inside its LAN or VPN. | The Persona server at %1$@ treats connections through the proxy as coming from the internet and refuses plain HTTP from there. Enter the Persona server's address inside its LAN or VPN. |
|  |  | zh-Hans | %1$@ 上的 hub 把经代理来的连接当作来自公网，拒绝这类明文 HTTP。请填 hub 在局域网或 VPN 内的地址。 | %1$@ 上的 Persona 服务器把经代理来的连接当作来自公网，拒绝这类明文 HTTP。请填 Persona 服务器在局域网或 VPN 内的地址。 |
|  |  | ja | %1$@のハブはプロキシ経由の接続をインターネットからのものとみなし、平文のHTTPを拒否します。LANまたはVPN内でのハブのアドレスを入力してください。 | %1$@の Persona サーバーはプロキシ経由の接続をインターネットからのものとみなし、平文のHTTPを拒否します。LANまたはVPN内での Persona サーバーのアドレスを入力してください。 |
| `The hub calls a direct API itself; the computers here can get the key too.` | provider › computers page footer (Settings/ProviderComputersPage.swift:90) | en | The hub calls a direct API itself; the computers here can get the key too. | The Persona server calls a direct API itself; the computers here can get the key too. |
|  |  | zh-Hans | 直接 API 由 hub 自己调用；这里的电脑也能拿到 Key。 | 直接 API 由 Persona 服务器自己调用；这里的电脑也能拿到 Key。 |
|  |  | ja | 直接 API はハブが自分で呼び出します。ここのコンピューターもキーを受け取れます。 | 直接 API は Persona サーバーが自分で呼び出します。ここのコンピューターもキーを受け取れます。 |
| `The hub calls the model directly. Available for uses like triage, translation, and knowledge processing.` | Settings › model launchers kind footer (Settings/ModelLaunchersView.swift:801) | en | The hub calls the model directly. Available for uses like triage, translation, and knowledge processing. | The Persona server calls the model directly. Available for uses like triage, translation, and knowledge processing. |
|  |  | zh-Hans | hub 直接请求模型，供分拣、翻译和知识处理等用途选择。 | Persona 服务器直接请求模型，供分拣、翻译和知识处理等用途选择。 |
|  |  | ja | ハブがモデルを直接呼び出します。仕分け、翻訳、ナレッジ処理などの用途で選択できます。 | Persona サーバーがモデルを直接呼び出します。仕分け、翻訳、ナレッジ処理などの用途で選択できます。 |
| `The hub calls this API directly; no agent is launched on a computer. Pick it for each use in “Model Configuration”.` | Settings › model launchers row note (Settings/ModelLaunchersView.swift:508) | en | The hub calls this API directly; no agent is launched on a computer. Pick it for each use in “Model Configuration”. | The Persona server calls this API directly; no agent is launched on a computer. Pick it for each use in “Model Configuration”. |
|  |  | zh-Hans | hub 直接请求此 API，不在电脑上启动 Agent。各用途在「模型配置」中选择它。 | Persona 服务器直接请求此 API，不在电脑上启动 Agent。各用途在「模型配置」中选择它。 |
|  |  | ja | ハブがこのAPIを直接呼び出し、コンピューター上でエージェントは起動しません。用途ごとに「モデル設定」で選択します。 | Persona サーバーがこのAPIを直接呼び出し、コンピューター上でエージェントは起動しません。用途ごとに「モデル設定」で選択します。 |
| `The hub can't be reached now, so Persona will send it when it can.` | notification quick reply result (Intents/HandleNotificationIntent.swift:197) | en | The hub can't be reached now, so Persona will send it when it can. | The Persona server can't be reached now, so Persona will send it when it can. |
|  |  | zh-Hans | 现在连不上 hub，Persona 会在能连上时再发。 | 现在连不上 Persona 服务器，Persona 会在能连上时再发。 |
|  |  | ja | 今は hub に接続できないため、接続できたときに Persona が送信します。 | 今は Persona サーバーに接続できないため、接続できたときに Persona が送信します。 |
| `The hub can't use this device's relay registration (%@).` | Settings › Notifications push status reason (App/PushHealth.swift:172) | en | The hub can't use this device's relay registration (%@). | The Persona server can't use this device's relay registration (%@). |
|  |  | zh-Hans | hub 用不了这台设备的中继登记（%@）。 | Persona 服务器用不了这台设备的中继登记（%@）。 |
|  |  | ja | hub はこのデバイスの中継登録を使えません（%@）。 | Persona サーバーはこのデバイスの中継登録を使えません（%@）。 |
| `The hub connects via `ssh %@`.` | computer detail › connection line (Machines/MachineDetailView.swift:478) | en | The hub connects via `ssh %1$@`. | The Persona server connects via `ssh %1$@`. |
|  |  | zh-Hans | hub 通过 `ssh %1$@` 接入。 | Persona 服务器通过 `ssh %1$@` 接入。 |
|  |  | ja | ハブは`ssh %1$@`で接続しています。 | Persona サーバーは`ssh %1$@`で接続しています。 |
| `The hub couldn't transcribe it, so this iPhone's transcript is used.` | meeting transcription state (Recording/MeetingTranscriptionViews.swift:174) | en | The hub couldn't transcribe it, so this iPhone's transcript is used. | The Persona server couldn't transcribe it, so this iPhone's transcript is used. |
|  |  | zh-Hans | hub 没能转写，所以用这台 iPhone 的转写。 | Persona 服务器没能转写，所以用这台 iPhone 的转写。 |
|  |  | ja | ハブで文字起こしできなかったため、この iPhone の文字起こしを使います。 | Persona サーバーで文字起こしできなかったため、この iPhone の文字起こしを使います。 |
| `The hub did not confirm the memory consolidation setting. Reload before trying again.` | Settings › memory consolidation error (Settings/MemoryDreamingModel.swift:65) | en | The hub did not confirm the memory consolidation setting. Reload before trying again. | The Persona server did not confirm the memory consolidation setting. Reload before trying again. |
|  |  | zh-Hans | Hub 未确认偏好记忆整理设置，请刷新后重试。 | Persona 服务器未确认偏好记忆整理设置，请刷新后重试。 |
|  |  | ja | ハブがメモリ自動整理の設定を確認できませんでした。再読み込みしてからやり直してください。 | Persona サーバーがメモリ自動整理の設定を確認できませんでした。再読み込みしてからやり直してください。 |
| `The hub did not confirm the new-conversation permission.` | agent follow-up permission error (Assistant/AgentFollowUp.swift:271) | en | The hub did not confirm the new-conversation permission. | The Persona server did not confirm the new-conversation permission. |
| `The hub did not confirm these approval phrases.` | owner approval settings error (Assistant/OwnerApprovalSettings.swift:104) | en | The hub did not confirm these approval phrases. | The Persona server did not confirm these approval phrases. |
|  |  | zh-Hans | Hub 未确认这些批准短语。 | Persona 服务器未确认这些批准短语。 |
|  |  | ja | ハブがこれらの承認フレーズを確認しませんでした。 | Persona サーバーがこれらの承認フレーズを確認しませんでした。 |
| `The hub did not confirm this approval setting.` | owner approval settings error (Assistant/OwnerApprovalSettings.swift:90) | en | The hub did not confirm this approval setting. | The Persona server did not confirm this approval setting. |
|  |  | zh-Hans | Hub 未确认这项批准设置。 | Persona 服务器未确认这项批准设置。 |
|  |  | ja | ハブがこの承認設定を確認しませんでした。 | Persona サーバーがこの承認設定を確認しませんでした。 |
| `The hub did not confirm this exact approval reply.` | approval reply error (Shared/APIClient.swift:1624) | en | The hub did not confirm this exact approval reply. | The Persona server did not confirm this exact approval reply. |
|  |  | zh-Hans | Hub 未确认这条精确批准回复。 | Persona 服务器未确认这条精确批准回复。 |
|  |  | ja | ハブがこの完全一致承認返信を確認しませんでした。 | Persona サーバーがこの完全一致承認返信を確認しませんでした。 |
| `The hub didn't answer for an hour, so the switch couldn't be undone.` | computer page › switch to Persona Link failure reason (Machines/LinkSwitchText.swift:32) | en | The hub didn't answer for an hour, so the switch couldn't be undone. | The Persona server didn't answer for an hour, so the switch couldn't be undone. |
|  |  | zh-Hans | hub 一小时内都没有应答，所以没能撤销这次切换。 | Persona 服务器一小时内都没有应答，所以没能撤销这次切换。 |
|  |  | ja | ハブが1時間応答しなかったため、切り替えを元に戻せませんでした。 | Persona サーバーが1時間応答しなかったため、切り替えを元に戻せませんでした。 |
| `The hub didn't confirm the removal.` | removal result (Shared/Removal.swift:14) | en | The hub didn't confirm the removal. | The Persona server didn't confirm the removal. |
|  |  | zh-Hans | 中心未确认移除操作。 | Persona 服务器未确认移除操作。 |
|  |  | ja | ハブから削除の確認が得られませんでした。 | Persona サーバーから削除の確認が得られませんでした。 |
| `The hub didn't respond. Try again later.` | timeout error in Inbox, Lark chats, app (Inbox/InboxConnectorViews.swift:180, App/AppModel.swift:6152, Inbox/Lark/LarkChatStates.swift:38) | en | The hub didn't respond. Try again later. | The Persona server didn't respond. Try again later. |
|  |  | zh-Hans | hub 一直没有回应，稍后重试。 | Persona 服务器一直没有回应，稍后重试。 |
|  |  | ja | ハブから応答がありません。しばらくしてから再試行してください。 | Persona サーバーから応答がありません。しばらくしてから再試行してください。 |
| `The hub didn't take Persona's part in this meeting. Choose the role again.` | meeting attendance problem (Recording/MeetingAttendanceViews.swift:110) | en | The hub didn't take Persona's part in this meeting. Choose the role again. | The Persona server didn't take Persona's part in this meeting. Choose the role again. |
|  |  | zh-Hans | hub 没有接受 Persona 在这场会议里的角色。请重新选择。 | Persona 服务器没有接受 Persona 在这场会议里的角色。请重新选择。 |
|  |  | ja | hub はこの会議での Persona の役割を受け付けませんでした。もう一度選んでください。 | Persona サーバーはこの会議での Persona の役割を受け付けませんでした。もう一度選んでください。 |
| `The hub doesn't accept this device's credentials (401)` | connection failure state (Shared/LiveConnection.swift:1056) | en | The hub doesn't accept this device's credentials (401) | The Persona server doesn't accept this device's credentials (401) |
|  |  | zh-Hans | hub 不认这台设备的凭据（401） | Persona 服务器不认这台设备的凭据（401） |
|  |  | ja | ハブがこのデバイスの認証情報を受け付けません（401） | Persona サーバーがこのデバイスの認証情報を受け付けません（401） |
| `The hub doesn't allow this device to read this conversation` | Inbox connector thread read error (Inbox/ConnectorThread/ConnectorThreadModels.swift:381) | en | The hub doesn't allow this device to read this conversation | The Persona server doesn't allow this device to read this conversation |
|  |  | zh-Hans | hub 不允许这台设备读这个会话 | Persona 服务器不允许这台设备读这个会话 |
|  |  | ja | hub はこのデバイスにこの会話の読み取りを許可していません | Persona サーバーはこのデバイスにこの会話の読み取りを許可していません |
| `The hub doesn't have Persona in this meeting yet. Try again in a moment.` | meeting ask error (Recording/MeetingAsk.swift:267) | en | The hub doesn't have Persona in this meeting yet. Try again in a moment. | The Persona server doesn't have Persona in this meeting yet. Try again in a moment. |
|  |  | zh-Hans | hub 还没把 Persona 加进这场会议。稍后再试。 | Persona 服务器还没把 Persona 加进这场会议。稍后再试。 |
|  |  | ja | hub はまだこの会議に Persona を加えていません。少ししてからもう一度お試しください。 | Persona サーバーはまだこの会議に Persona を加えていません。少ししてからもう一度お試しください。 |
| `The hub doesn't have this connector` | Settings › connectors error (Settings/ConnectorsViews.swift:931) | en | The hub doesn't have this connector | The Persona server doesn't have this connector |
|  |  | zh-Hans | hub 上没有这个连接器 | Persona 服务器上没有这个连接器 |
|  |  | ja | ハブにこのコネクタはありません | Persona サーバーにこのコネクタはありません |
| `The hub doesn't support HTML card links` | chat HTML card link error (Chat/AssistantViewModel.swift:31) | en | The hub doesn't support HTML card links | The Persona server doesn't support HTML card links |
|  |  | zh-Hans | hub 不支持 HTML 卡片链接 | Persona 服务器不支持 HTML 卡片链接 |
|  |  | ja | ハブはHTMLカードのリンクに対応していません | Persona サーバーはHTMLカードのリンクに対応していません |
| `The hub doesn't take Persona Link connections yet. Turn on its TLS port or give it an https address first, under Network & access on the hub's admin page.` | computer page › switch to Persona Link failure reason (Machines/LinkSwitchText.swift:27) | en | The hub doesn't take Persona Link connections yet. Turn on its TLS port or give it an https address first, under Network & access on the hub's admin page. | The Persona server doesn't take Persona Link connections yet. Turn on its TLS port or give it an https address first, under Server admin › Network & access. |
|  |  | zh-Hans | hub 还不接受 Persona Link 连接。请先在 hub 管理页面的「网络与访问」里开启 TLS 端口，或设置 https 地址。 | Persona 服务器还不接受 Persona Link 连接。请先在「服务器管理 › 网络与访问」里开启 TLS 端口，或设置 https 地址。 |
|  |  | ja | ハブはまだPersona Linkの接続を受け付けていません。先にハブの管理ページの「ネットワークとアクセス」で、TLSポートを有効にするかhttpsのアドレスを設定してください。 | Persona サーバーはまだPersona Linkの接続を受け付けていません。先に「サーバー管理 › ネットワークとアクセス」で、TLSポートを有効にするかhttpsのアドレスを設定してください。 |
| `The hub doesn’t have this voice extension` | voice error note (Voice/VoiceNotes.swift:177) | en | The hub doesn’t have this voice extension | The Persona server doesn’t have this voice extension |
|  |  | zh-Hans | hub 上没有这个语音扩展 | Persona 服务器上没有这个语音扩展 |
|  |  | ja | ハブにこの音声拡張機能がありません | Persona サーバーにこの音声拡張機能がありません |
| `The hub has no avatar for this phone: update the hub, or the app hasn't told it yet (pushes won't carry the avatar)` | hidden Dynamic Island diagnostics screen, conclusion (Settings/IslandDiagnosticsView.swift:149) | en | The hub has no avatar for this phone: update the hub, or the app hasn't told it yet (pushes won't carry the avatar) | The Persona server has no avatar for this phone: update the Persona server, or the app hasn't told it yet (pushes won't carry the avatar) |
|  |  | zh-Hans | hub 没有这台手机的形象：hub 要更新，或 App 还没告诉它（推送里不会带形象） | Persona 服务器没有这台手机的形象：Persona 服务器要更新，或 App 还没告诉它（推送里不会带形象） |
|  |  | ja | ハブにこのiPhoneのアバターがありません。ハブを更新する必要があるか、アプリがまだ伝えていません（プッシュにはアバターが含まれません） | Persona サーバーにこのiPhoneのアバターがありません。Persona サーバーを更新する必要があるか、アプリがまだ伝えていません（プッシュにはアバターが含まれません） |
| `The hub has no Persona Link build for this computer's system.` | computer page › switch to Persona Link failure reason (Machines/LinkSwitchText.swift:42) | en | The hub has no Persona Link build for this computer's system. | The Persona server has no Persona Link build for this computer's system. |
|  |  | zh-Hans | hub 没有适合这台电脑系统的 Persona Link 版本。 | Persona 服务器没有适合这台电脑系统的 Persona Link 版本。 |
|  |  | ja | このコンピューターのシステム向けのPersona Linkがハブにありません。 | このコンピューターのシステム向けのPersona Linkが Persona サーバーにありません。 |
| `The hub has no push registration for this device.` | Settings › Notifications push status reason (App/PushHealth.swift:126) | en | The hub has no push registration for this device. | The Persona server has no push registration for this device. |
|  |  | zh-Hans | hub 没有这台设备的推送注册。 | Persona 服务器没有这台设备的推送注册。 |
|  |  | ja | ハブにこのデバイスのプッシュ登録がありません。 | Persona サーバーにこのデバイスのプッシュ登録がありません。 |
| `The hub hasn't been updated yet, so it can't end this from here. End it on the device that's recording.` | meeting end refusal (Recording/MeetingHubStop.swift:220) | en | The hub hasn't been updated yet, so it can't end this from here. End it on the device that's recording. | The Persona server hasn't been updated yet, so it can't end this from here. End it on the device that's recording. |
|  |  | zh-Hans | hub 还没更新，这里结束不了。请到正在录音的那台设备上结束。 | Persona 服务器还没更新，这里结束不了。请到正在录音的那台设备上结束。 |
|  |  | ja | ハブがまだ更新されていないため、ここからは終了できません。録音しているデバイスで終了してください。 | Persona サーバーがまだ更新されていないため、ここからは終了できません。録音しているデバイスで終了してください。 |
| `The hub hasn't said which way it pushes to this device.` | Settings › Notifications push status reason (App/PushHealth.swift:199) | en | The hub hasn't said which way it pushes to this device. | The Persona server hasn't said which way it pushes to this device. |
|  |  | zh-Hans | hub 没说给这台设备的推送走哪条路。 | Persona 服务器没说给这台设备的推送走哪条路。 |
|  |  | ja | hub はこのデバイスへのプッシュ経路を返していません。 | Persona サーバーはこのデバイスへのプッシュ経路を返していません。 |
| `The hub hasn't turned on secure connections yet, so computers can't join. Turn them on in the hub's admin page, then try again.` | Add Computer error (Machines/AddComputerView.swift:118) | en | The hub hasn't turned on secure connections yet, so computers can't join. Turn them on in the hub's admin page, then try again. | The Persona server hasn't turned on secure connections yet, so computers can't join. Turn them on in Server admin, then try again. |
|  |  | zh-Hans | hub 还没打开安全连接，电脑接不进来。到 hub 的管理界面里打开安全连接后再试。 | Persona 服务器还没打开安全连接，电脑接不进来。到「服务器管理」里打开安全连接后再试。 |
|  |  | ja | hub で安全な接続がまだオンになっていないため、コンピュータを接続できません。hub の管理画面でオンにしてから、もう一度試してください。 | Persona サーバーで安全な接続がまだオンになっていないため、コンピュータを接続できません。「サーバー管理」でオンにしてから、もう一度試してください。 |
| `The hub hasn’t said whether it finished after a long wait. Pull down to refresh.` | extension operation late status (Settings/ExtensionOperations.swift:302) | en | The hub hasn’t said whether it finished after a long wait. Pull down to refresh. | The Persona server hasn’t said whether it finished after a long wait. Pull down to refresh. |
|  |  | zh-Hans | 等了很久 hub 还没说做完没有，下拉刷新看看。 | 等了很久 Persona 服务器还没说做完没有，下拉刷新看看。 |
|  |  | ja | 長く待ちましたが、hubから完了の知らせがありません。下に引いて更新してください。 | 長く待ちましたが、Persona サーバーから完了の知らせがありません。下に引いて更新してください。 |
| `The hub holds Persona to these limits in a meeting, whatever it is asked.` | Settings › Meetings footer (Settings/MeetingSettingsView.swift:107) | en | The hub holds Persona to these limits in a meeting, whatever it is asked. | The Persona server holds Persona to these limits in a meeting, whatever it is asked. |
|  |  | zh-Hans | 会议中不管被问什么，hub 都让 Persona 守住这些限制。 | 会议中不管被问什么，Persona 服务器都让 Persona 守住这些限制。 |
|  |  | ja | 会議中は何を聞かれても、hub が Persona にこの制限を守らせます。 | 会議中は何を聞かれても、Persona サーバーが Persona にこの制限を守らせます。 |
| `The hub is downloading, verifying, unpacking and starting it; a large extension takes a minute or two. You can leave this page and come back to it.` | extension install / upgrade progress (Settings/ExtensionOperations.swift:448) | en | The hub is downloading, verifying, unpacking and starting it; a large extension takes a minute or two. You can leave this page and come back to it. | The Persona server is downloading, verifying, unpacking and starting it; a large extension takes a minute or two. You can leave this page and come back to it. |
|  |  | zh-Hans | hub 在下载、校验、解包并启动它，大的扩展要一两分钟。可以先离开这一页，回来还能看到。 | Persona 服务器在下载、校验、解包并启动它，大的扩展要一两分钟。可以先离开这一页，回来还能看到。 |
|  |  | ja | hubがダウンロード、検証、展開、起動を行っています。大きな拡張機能は1〜2分かかります。このページを離れても、戻れば確認できます。 | Persona サーバーがダウンロード、検証、展開、起動を行っています。大きな拡張機能は1〜2分かかります。このページを離れても、戻れば確認できます。 |
| `The hub is finishing the transcript…` | meeting transcription state (Recording/MeetingTranscriptionViews.swift:176) | en | The hub is finishing the transcript… | The Persona server is finishing the transcript… |
|  |  | zh-Hans | hub 正在完成文字稿… | Persona 服务器正在完成文字稿… |
|  |  | ja | ハブが文字起こしを仕上げています… | Persona サーバーが文字起こしを仕上げています… |
| `The hub is out of date; some features won't work` | Settings hub update notice (Settings/HubUpdateViews.swift:835) | en | The hub is out of date; some features won't work | The Persona server is out of date; some features won't work |
|  |  | zh-Hans | hub 版本太旧，部分功能用不了 | Persona 服务器版本太旧，部分功能用不了 |
|  |  | ja | ハブのバージョンが古いため、一部の機能が使えません | Persona サーバーのバージョンが古いため、一部の機能が使えません |
| `The hub is stopping it and deleting its files and data. You can leave this page and come back to it.` | extension uninstall progress (Settings/ExtensionOperations.swift:449) | en | The hub is stopping it and deleting its files and data. You can leave this page and come back to it. | The Persona server is stopping it and deleting its files and data. You can leave this page and come back to it. |
|  |  | zh-Hans | hub 在停下它、删掉它的文件和数据。可以先离开这一页，回来还能看到。 | Persona 服务器在停下它、删掉它的文件和数据。可以先离开这一页，回来还能看到。 |
|  |  | ja | hubが停止し、ファイルとデータを削除しています。このページを離れても、戻れば確認できます。 | Persona サーバーが停止し、ファイルとデータを削除しています。このページを離れても、戻れば確認できます。 |
| `The hub is too old for this button` | Assistant brief / to-verify card outcome (Assistant/Tasks/BriefCard.swift:345, ToVerifyCard.swift:493) | en | The hub is too old for this button | The Persona server is too old for this button |
|  |  | zh-Hans | hub 版本太旧，用不了这个按钮 | Persona 服务器版本太旧，用不了这个按钮 |
|  |  | ja | ハブのバージョンが古いため、このボタンは使えません | Persona サーバーのバージョンが古いため、このボタンは使えません |
| `The hub is too old to change files. Update the hub and try again.` | folder edit error (Session/FolderEdits.swift:130) | en | The hub is too old to change files. Update the hub and try again. | The Persona server is too old to change files. Update the Persona server and try again. |
|  |  | zh-Hans | hub 版本太旧，不能修改文件。请更新 hub 后再试。 | Persona 服务器版本太旧，不能修改文件。请更新 Persona 服务器后再试。 |
|  |  | ja | hub が古いため、ファイルを変更できません。hub を更新してからもう一度お試しください。 | Persona サーバーが古いため、ファイルを変更できません。Persona サーバーを更新してからもう一度お試しください。 |
| `The hub is too old to keep a chat order. Update the hub and try again.` | toast when reordering chats (Assistant/ConversationArrange.swift:8) | en | The hub is too old to keep a chat order. Update the hub and try again. | The Persona server is too old to keep a chat order. Update the Persona server and try again. |
|  |  | zh-Hans | hub 版本太旧，还不能保存对话顺序：更新 hub 后再试 | Persona 服务器版本太旧，还不能保存对话顺序：更新 Persona 服务器后再试 |
|  |  | ja | ハブのバージョンが古いため、チャットの順序を保存できません。ハブを更新してからもう一度お試しください。 | Persona サーバーのバージョンが古いため、チャットの順序を保存できません。Persona サーバーを更新してからもう一度お試しください。 |
| `The hub is too old to receive files. Update the hub and try again.` | file attach / share error (Chat/FileAttach.swift:56, Shared/ShareTargets.swift:235) | en | The hub is too old to receive files. Update the hub and try again. | The Persona server is too old to receive files. Update the Persona server and try again. |
|  |  | zh-Hans | hub 版本太旧，还不能发送文件：更新 hub 后再试 | Persona 服务器版本太旧，还不能发送文件：更新 Persona 服务器后再试 |
|  |  | ja | ハブのバージョンが古いため、ファイルを送信できません。ハブを更新してからもう一度お試しください。 | Persona サーバーのバージョンが古いため、ファイルを送信できません。Persona サーバーを更新してからもう一度お試しください。 |
| `The hub is too old to send videos. Update the hub and try again.` | video attach error toast (Chat/VideoAttach.swift:309) | en | The hub is too old to send videos. Update the hub and try again. | The Persona server is too old to send videos. Update the Persona server and try again. |
|  |  | zh-Hans | hub 版本太旧，还不能发送视频：更新 hub 后再试 | Persona 服务器版本太旧，还不能发送视频：更新 Persona 服务器后再试 |
|  |  | ja | ハブのバージョンが古いため、ビデオを送信できません。ハブを更新してから再試行してください | Persona サーバーのバージョンが古いため、ビデオを送信できません。Persona サーバーを更新してから再試行してください |
| `The hub is too old to upload into folders. Update the hub and try again.` | folder upload error (Session/FolderTransfers.swift:105) | en | The hub is too old to upload into folders. Update the hub and try again. | The Persona server is too old to upload into folders. Update the Persona server and try again. |
|  |  | zh-Hans | hub 版本太旧，还不能上传到文件夹：更新 hub 后再试 | Persona 服务器版本太旧，还不能上传到文件夹：更新 Persona 服务器后再试 |
|  |  | ja | hub が古いため、フォルダにアップロードできません。hub を更新してからもう一度お試しください。 | Persona サーバーが古いため、フォルダにアップロードできません。Persona サーバーを更新してからもう一度お試しください。 |
| `The hub is turning the day's text into a timeline, key points and suggested to-dos.` | recording day view waiting state (Recording/RecordingDayView.swift:260) | en | The hub is turning the day's text into a timeline, key points and suggested to-dos. | The Persona server is turning the day's text into a timeline, key points and suggested to-dos. |
|  |  | zh-Hans | hub 正在把当天的文字整理成时间线、要点和建议的待办。 | Persona 服务器正在把当天的文字整理成时间线、要点和建议的待办。 |
|  |  | ja | ハブがその日のテキストをタイムライン、要点、ToDoの提案にまとめています。 | Persona サーバーがその日のテキストをタイムライン、要点、ToDoの提案にまとめています。 |
| `The hub is turning the transcript into key points, decisions, action items and open questions.` | meeting minutes waiting state (Recording/RecordingMinutesView.swift:359) | en | The hub is turning the transcript into key points, decisions, action items and open questions. | The Persona server is turning the transcript into key points, decisions, action items and open questions. |
|  |  | zh-Hans | hub 正在把转写整理成要点、决定、待办和未决问题。 | Persona 服务器正在把转写整理成要点、决定、待办和未决问题。 |
|  |  | ja | hubが文字起こしを要点・決定事項・ToDo・未解決の課題にまとめています。 | Persona サーバーが文字起こしを要点・決定事項・ToDo・未解決の課題にまとめています。 |
| `The hub is updating to a new version. It'll disconnect briefly while it restarts, then reconnect automatically.` | connection details while the server restarts (Views/ConnectionTitle.swift:97) | en | The hub is updating to a new version. It'll disconnect briefly while it restarts, then reconnect automatically. | The Persona server is updating to a new version. It'll disconnect briefly while it restarts, then reconnect automatically. |
|  |  | zh-Hans | hub 正在更新到新版本，重启期间会断开一会儿，好了自动连上。 | Persona 服务器正在更新到新版本，重启期间会断开一会儿，好了自动连上。 |
|  |  | ja | ハブを新しいバージョンに更新しています。再起動中は一時的に切断され、完了すると自動で再接続します。 | Persona サーバーを新しいバージョンに更新しています。再起動中は一時的に切断され、完了すると自動で再接続します。 |
| `The hub isn't connected to Lark yet: run the Lark gateway on the hub machine and add it under lark in the assistant's manager.json (docs/extensions/feishu.md).` | Settings › connectors Lark footer (Settings/ConnectorsViews.swift:622) | en | The hub isn't connected to Lark yet: run the Lark gateway on the hub machine and add it under lark in the assistant's manager.json (docs/extensions/feishu.md). | The Persona server isn't connected to Lark yet: run the Lark gateway on the computer running the Persona server and add it under lark in the assistant's manager.json (docs/extensions/feishu.md). |
|  |  | zh-Hans | hub 还没接飞书：在 hub 所在的机器上运行飞书网关，并在助手的 manager.json 的 lark 里填上它（docs/extensions/feishu.md）。 | Persona 服务器还没接飞书：在运行 Persona 服务器的电脑上运行飞书网关，并在助手的 manager.json 的 lark 里填上它（docs/extensions/feishu.md）。 |
|  |  | ja | ハブはまだLarkに接続されていません。ハブのマシンでLarkゲートウェイを実行し、アシスタントのmanager.jsonのlarkに設定してください（docs/extensions/feishu.md）。 | Persona サーバーはまだLarkに接続されていません。Persona サーバーを動かしているコンピューターでLarkゲートウェイを実行し、アシスタントのmanager.jsonのlarkに設定してください（docs/extensions/feishu.md）。 |
| `The hub isn't ready. Try again in a moment.` | meeting conversation error (Recording/MeetingConversation.swift:545) | en | The hub isn't ready. Try again in a moment. | The Persona server isn't ready. Try again in a moment. |
|  |  | zh-Hans | hub 还没准备好。稍后再试。 | Persona 服务器还没准备好。稍后再试。 |
|  |  | ja | ハブの準備ができていません。少ししてからもう一度お試しください。 | Persona サーバーの準備ができていません。少ししてからもう一度お試しください。 |
| `The hub isn't responding%@. Try again later.` | Siri / Shortcuts error sentence (Intents/IntentSupport.swift:132) | en | The hub isn't responding%1$@. Try again later. | The Persona server isn't responding%1$@. Try again later. |
|  |  | zh-Hans | hub 没响应%1$@，稍后再试。 | Persona 服务器没响应%1$@，稍后再试。 |
|  |  | ja | ハブが応答しません%1$@。しばらくしてからもう一度お試しください。 | Persona サーバーが応答しません%1$@。しばらくしてからもう一度お試しください。 |
| `The hub isn't transcribing right now.` | meeting transcription fallback notice (Recording/MeetingTranscriptionViews.swift:72) | en | The hub isn't transcribing right now. | The Persona server isn't transcribing right now. |
|  |  | zh-Hans | hub 暂时没有在转写。 | Persona 服务器暂时没有在转写。 |
|  |  | ja | ハブは今、文字起こしできていません。 | Persona サーバーは今、文字起こしできていません。 |
| `The hub isn't transcribing right now. Showing this iPhone's transcript.` | meeting transcription fallback notice (Recording/MeetingTranscriptionViews.swift:73) | en | The hub isn't transcribing right now. Showing this iPhone's transcript. | The Persona server isn't transcribing right now. Showing this iPhone's transcript. |
|  |  | zh-Hans | hub 暂时没有在转写。先显示这台 iPhone 的转写。 | Persona 服务器暂时没有在转写。先显示这台 iPhone 的转写。 |
|  |  | ja | ハブは今、文字起こしできていません。この iPhone の文字起こしを表示しています。 | Persona サーバーは今、文字起こしできていません。この iPhone の文字起こしを表示しています。 |
| `The hub isn't transcribing right now: %@ had an error. The hub tries again by itself.` | meeting transcription problem (Recording/MeetingTranscriptionViews.swift:121) | en | The hub isn't transcribing right now: %1$@ had an error. The hub tries again by itself. | The Persona server isn't transcribing right now: %1$@ had an error. The Persona server tries again by itself. |
|  |  | zh-Hans | hub 暂时没有在转写：「%1$@」出错了，hub 会自己重试。 | Persona 服务器暂时没有在转写：「%1$@」出错了，Persona 服务器会自己重试。 |
|  |  | ja | ハブは今、文字起こしできていません：「%1$@」でエラーが起きました。ハブが自動で再試行します。 | Persona サーバーは今、文字起こしできていません：「%1$@」でエラーが起きました。Persona サーバーが自動で再試行します。 |
| `The hub isn't transcribing right now: %@ is busy, maybe because too many sessions are running at once or its quota is used up. The hub tries again by itself; if this goes on, check what's left in its console.` | meeting transcription problem (Recording/MeetingTranscriptionViews.swift:117) | en | The hub isn't transcribing right now: %1$@ is busy, maybe because too many sessions are running at once or its quota is used up. The hub tries again by itself; if this goes on, check what's left in its console. | The Persona server isn't transcribing right now: %1$@ is busy, maybe because too many sessions are running at once or its quota is used up. The Persona server tries again by itself; if this goes on, check what's left in its console. |
|  |  | zh-Hans | hub 暂时没有在转写：「%1$@」正忙，可能是同时进行的会话太多或额度用完。hub 会自己重试；一直这样的话，请到它的控制台查看剩余额度。 | Persona 服务器暂时没有在转写：「%1$@」正忙，可能是同时进行的会话太多或额度用完。Persona 服务器会自己重试；一直这样的话，请到它的控制台查看剩余额度。 |
|  |  | ja | ハブは今、文字起こしできていません：「%1$@」が混み合っています。同時に実行中のセッションが多すぎるか、利用枠を使い切った可能性があります。ハブが自動で再試行します。続く場合は、サービスのコンソールで残りの利用枠を確認してください。 | Persona サーバーは今、文字起こしできていません：「%1$@」が混み合っています。同時に実行中のセッションが多すぎるか、利用枠を使い切った可能性があります。Persona サーバーが自動で再試行します。続く場合は、サービスのコンソールで残りの利用枠を確認してください。 |
| `The hub isn't transcribing right now: %@ refused the requests, maybe because speech recognition isn't turned on for the account, or its quota ran out or expired. The hub tries again by itself; if this goes on, check in its console.` | meeting transcription problem (Recording/MeetingTranscriptionViews.swift:115) | en | The hub isn't transcribing right now: %1$@ refused the requests, maybe because speech recognition isn't turned on for the account, or its quota ran out or expired. The hub tries again by itself; if this goes on, check in its console. | The Persona server isn't transcribing right now: %1$@ refused the requests, maybe because speech recognition isn't turned on for the account, or its quota ran out or expired. The Persona server tries again by itself; if this goes on, check in its console. |
|  |  | zh-Hans | hub 暂时没有在转写：「%1$@」拒绝了请求，可能是语音识别资源未开通，或额度用完、已到期。hub 会自己重试；一直这样的话，请到它的控制台查看。 | Persona 服务器暂时没有在转写：「%1$@」拒绝了请求，可能是语音识别资源未开通，或额度用完、已到期。Persona 服务器会自己重试；一直这样的话，请到它的控制台查看。 |
|  |  | ja | ハブは今、文字起こしできていません：「%1$@」がリクエストを拒否しました。音声認識が有効になっていないか、利用枠を使い切ったか期限が切れた可能性があります。ハブが自動で再試行します。続く場合は、サービスのコンソールで確認してください。 | Persona サーバーは今、文字起こしできていません：「%1$@」がリクエストを拒否しました。音声認識が有効になっていないか、利用枠を使い切ったか期限が切れた可能性があります。Persona サーバーが自動で再試行します。続く場合は、サービスのコンソールで確認してください。 |
| `The hub isn't transcribing right now: it can't reach %@. It tries again by itself; if this goes on, check the hub machine's network.` | meeting transcription problem (Recording/MeetingTranscriptionViews.swift:119) | en | The hub isn't transcribing right now: it can't reach %1$@. It tries again by itself; if this goes on, check the hub machine's network. | The Persona server isn't transcribing right now: it can't reach %1$@. It tries again by itself; if this goes on, check the network of the computer running the Persona server. |
|  |  | zh-Hans | hub 暂时没有在转写：hub 连不上「%1$@」。hub 会自己重试；一直这样的话，请检查 hub 所在机器的网络。 | Persona 服务器暂时没有在转写：它连不上「%1$@」。它会自己重试；一直这样的话，请检查运行 Persona 服务器的电脑的网络。 |
|  |  | ja | ハブは今、文字起こしできていません：ハブから「%1$@」に接続できません。ハブが自動で再試行します。続く場合は、ハブのマシンのネットワークを確認してください。 | Persona サーバーは今、文字起こしできていません：「%1$@」に接続できません。自動で再試行します。続く場合は、Persona サーバーを動かしているコンピューターのネットワークを確認してください。 |
| `The Hub Itself` | provider wizard "Send Through" picker option, next to computers (Settings/ProviderWizardView.swift:762) | en | The Hub Itself | The Persona Server Itself |
|  |  | zh-Hans | hub 自己 | Persona 服务器自己 |
|  |  | ja | ハブ自身 | Persona サーバー自身 |
| `The hub keeps only the reference and fetches the key from its provider when it's needed.` | provider wizard key footer (Settings/ProviderWizardView.swift:490) | en | The hub keeps only the reference and fetches the key from its provider when it's needed. | The Persona server keeps only the reference and fetches the key from its provider when it's needed. |
|  |  | zh-Hans | hub 只保存引用，需要 Key 时再从它的提供方取。 | Persona 服务器只保存引用，需要 Key 时再从它的提供方取。 |
|  |  | ja | ハブは参照だけを保存し、キーが必要になったときに提供元から取得します。 | Persona サーバーは参照だけを保存し、キーが必要になったときに提供元から取得します。 |
| `The hub keeps only the reference and fetches the key from its provider when it's needed. The key is handed to the computer only at launch and never sent back to apps.` | provider wizard gateway footer (Settings/ProviderWizardView.swift:754) | en | The hub keeps only the reference and fetches the key from its provider when it's needed. The key is handed to the computer only at launch and never sent back to apps. | The Persona server keeps only the reference and fetches the key from its provider when it's needed. The key is handed to the computer only at launch and never sent back to apps. |
|  |  | zh-Hans | hub 只保存引用，需要 Key 时再从它的提供方取；启动时才交给那台电脑，不会返回到客户端。 | Persona 服务器只保存引用，需要 Key 时再从它的提供方取；启动时才交给那台电脑，不会返回到客户端。 |
|  |  | ja | ハブは参照だけを保存し、キーが必要になったときに提供元から取得します。キーは起動時にのみそのコンピューターへ渡され、クライアントには返されません。 | Persona サーバーは参照だけを保存し、キーが必要になったときに提供元から取得します。キーは起動時にのみそのコンピューターへ渡され、クライアントには返されません。 |
| `The hub needs an update before it can switch computers.` | computer page › switch to Persona Link failure reason (Machines/LinkSwitchText.swift:28) | en | The hub needs an update before it can switch computers. | The Persona server needs an update before it can switch computers. |
|  |  | zh-Hans | hub 需要更新后才能切换电脑。 | Persona 服务器需要更新后才能切换电脑。 |
|  |  | ja | コンピューターを切り替えるには、ハブを更新する必要があります。 | コンピューターを切り替えるには、Persona サーバーを更新する必要があります。 |
| `The hub no longer accepts this device's credentials. They may have been revoked in Devices settings (under Advanced › Devices & Pairing on Apple, or Advanced on Web), or the last pairing didn't finish. Generate a new pairing code on the hub machine and scan it again to fix it.` | connection details when the pairing is rejected (Views/ConnectionTitle.swift:172) | en | The hub no longer accepts this device's credentials. They may have been revoked in Devices settings (under Advanced › Devices & Pairing on Apple, or Advanced on Web), or the last pairing didn't finish. Generate a new pairing code on the hub machine and scan it again to fix it. | The Persona server no longer accepts this device's credentials. They may have been revoked in Devices settings (under Devices & Persona Server › Devices & Pairing on Apple, or directly in Settings on the web), or the last pairing didn't finish. Generate a new pairing code on the computer running the Persona server and scan it again to fix it. |
|  |  | zh-Hans | hub 不再认这台设备的凭据：它可能在设备设置里被撤销了（Apple 设备在「设置 › 高级 › 设备与配对 › 设备」，网页端在「设置 › 高级 › 设备」，Android 在「设置 › 设备」），或者上次配对没有完成。在 hub 所在的机器上生成新的配对码，重新扫码就能恢复。 | Persona 服务器不再认这台设备的凭据：它可能在设备设置里被撤销了（Apple 设备在「设置 › 设备与 Persona 服务器 › 设备与配对 › 设备」，网页端在「设置 › 设备」，Android 在「设置 › 设备」），或者上次配对没有完成。在运行 Persona 服务器的电脑上生成新的配对码，重新扫码就能恢复。 |
|  |  | ja | ハブはこのデバイスの認証情報を受け付けなくなりました。デバイス設定（Apple デバイスでは「設定 › 詳細設定 › デバイスとペアリング › デバイス」、Web では「設定 › 詳細 › デバイス」、Android では「設定 › デバイス」）で取り消されたか、前回のペアリングが完了していない可能性があります。ハブのマシンで新しいペアリングコードを生成し、もう一度スキャンすると復旧します。 | Persona サーバーはこのデバイスの認証情報を受け付けなくなりました。デバイス設定（Apple デバイスでは「設定 › デバイスと Persona サーバー › デバイスとペアリング › デバイス」、Web では「設定 › デバイス」、Android では「設定 › デバイス」）で取り消されたか、前回のペアリングが完了していない可能性があります。Persona サーバーを動かしているコンピューターで新しいペアリングコードを生成し、もう一度スキャンすると復旧します。 |
| `The hub no longer accepts this device; pair again and retry` | voice error note (Voice/VoiceNotes.swift:175) | en | The hub no longer accepts this device; pair again and retry | The Persona server no longer accepts this device; pair again and retry |
|  |  | zh-Hans | hub 不认这台设备了，重新配对后再试 | Persona 服务器不认这台设备了，重新配对后再试 |
|  |  | ja | ハブがこのデバイスを認識しません。再ペアリングしてからお試しください | Persona サーバーがこのデバイスを認識しません。再ペアリングしてからお試しください |
| `The hub opens the persistent connection itself, so it doesn't need a public address.` | Settings › Lark bot footer (Settings/FeishuBotView.swift:223) | en | The hub opens the persistent connection itself, so it doesn't need a public address. | The Persona server opens the persistent connection itself, so it doesn't need a public address. |
|  |  | zh-Hans | 长连接由 hub 主动连出去，hub 不需要公网地址。 | 长连接由 Persona 服务器主动连出去，Persona 服务器不需要公网地址。 |
|  |  | ja | 永続接続はハブから外向きに張るため、ハブに公開アドレスは不要です。 | 永続接続は Persona サーバーから外向きに張るため、Persona サーバーに公開アドレスは不要です。 |
| `The hub refused the connection (%lld)` | CarPlay voice screen error (Modules/Voice/CarPlay/CarPlayVoiceScreen.swift:185) | en | The hub refused the connection (%1$lld) | The Persona server refused the connection (%1$lld) |
|  |  | zh-Hans | hub 拒绝了连接（%1$lld） | Persona 服务器拒绝了连接（%1$lld） |
|  |  | ja | ハブが接続を拒否しました（%1$lld） | Persona サーバーが接続を拒否しました（%1$lld） |
| `The hub refused this request (HTTP %lld). [Integrations Error]` | integrations error (Features/Integrations/IntegrationsPresentation.swift:344) | en | The hub refused this request (HTTP %lld). | The Persona server refused this request (HTTP %lld). |
|  |  | zh-Hans | Hub 拒绝了此请求（HTTP %lld）。 | Persona 服务器拒绝了此请求（HTTP %lld）。 |
|  |  | ja | ハブがこのリクエストを拒否しました（HTTP %lld）。 | Persona サーバーがこのリクエストを拒否しました（HTTP %lld）。 |
| `The hub restarted while answering. Try again.` | meeting ask error (Recording/MeetingAsk.swift:262) | en | The hub restarted while answering. Try again. | The Persona server restarted while answering. Try again. |
|  |  | zh-Hans | hub 在回答时重启了。再试一次。 | Persona 服务器在回答时重启了。再试一次。 |
|  |  | ja | 回答中に hub が再起動しました。もう一度お試しください。 | 回答中に Persona サーバーが再起動しました。もう一度お試しください。 |
| `The hub returned an error (HTTP %@).` | port preview error (Code/PortForwarder.swift:68) | en | The hub returned an error (HTTP %1$@). | The Persona server returned an error (HTTP %1$@). |
|  |  | zh-Hans | hub 返回了错误（HTTP %1$@）。 | Persona 服务器返回了错误（HTTP %1$@）。 |
|  |  | ja | ハブからエラーが返されました（HTTP %1$@）。 | Persona サーバーからエラーが返されました（HTTP %1$@）。 |
| `The hub returned an error (HTTP %lld). Try again.` | sidebar navigation error (Features/NavigationSchedules/SidebarNavigationController.swift:532) | en | The hub returned an error (HTTP %lld). Try again. | The Persona server returned an error (HTTP %lld). Try again. |
|  |  | zh-Hans | Hub 返回错误（HTTP %lld），请重试。 | Persona 服务器返回错误（HTTP %lld），请重试。 |
|  |  | ja | ハブからエラーが返されました（HTTP %lld）。もう一度お試しください。 | Persona サーバーからエラーが返されました（HTTP %lld）。もう一度お試しください。 |
| `The hub returned an unexpected response. [Integrations Error]` | integrations error (Features/Integrations/IntegrationsPresentation.swift:337) | en | The hub returned an unexpected response. | The Persona server returned an unexpected response. |
|  |  | zh-Hans | Hub 返回了意外的响应。 | Persona 服务器返回了意外的响应。 |
|  |  | ja | ハブから予期しない応答が返されました。 | Persona サーバーから予期しない応答が返されました。 |
| `The hub returned no water record.` | Log Water shortcut error (Shared/LogWaterIntent.swift:59) | en | The hub returned no water record. | The Persona server returned no water record. |
|  |  | zh-Hans | hub 没有返回喝水记录。 | Persona 服务器没有返回喝水记录。 |
|  |  | ja | ハブから水分の記録が返されませんでした。 | Persona サーバーから水分の記録が返されませんでした。 |
| `The hub runs this assistant itself. It can't be deleted or installed elsewhere` | Settings › assistants install error (Settings/ManagersModel.swift:239) | en | The hub runs this assistant itself. It can't be deleted or installed elsewhere | The Persona server runs this assistant itself. It can't be deleted or installed elsewhere |
|  |  | zh-Hans | 这是 hub 自己运行的助手，不能删除或换地方装 | 这是 Persona 服务器自己运行的助手，不能删除或换地方装 |
|  |  | ja | これはハブ自身が動かすアシスタントです。削除や別の場所へのインストールはできません | これは Persona サーバー自身が動かすアシスタントです。削除や別の場所へのインストールはできません |
| `The hub sent an unexpected navigation response.` | sidebar navigation error (Features/NavigationSchedules/SidebarNavigationController.swift:534) | en | The hub sent an unexpected navigation response. | The Persona server sent an unexpected navigation response. |
|  |  | zh-Hans | Hub 返回了无法解析的导航配置响应。 | Persona 服务器返回了无法解析的导航配置响应。 |
|  |  | ja | ハブから予期しないナビゲーション応答が返されました。 | Persona サーバーから予期しないナビゲーション応答が返されました。 |
| `The hub stopped transcribing this meeting.` | meeting transcription fallback notice (Recording/MeetingTranscriptionViews.swift:69) | en | The hub stopped transcribing this meeting. | The Persona server stopped transcribing this meeting. |
|  |  | zh-Hans | hub 已停止转写这场会议。 | Persona 服务器已停止转写这场会议。 |
|  |  | ja | ハブはこの会議の文字起こしを止めました。 | Persona サーバーはこの会議の文字起こしを止めました。 |
| `The hub stopped transcribing this meeting. Showing this iPhone's transcript.` | meeting transcription fallback notice (Recording/MeetingTranscriptionViews.swift:70) | en | The hub stopped transcribing this meeting. Showing this iPhone's transcript. | The Persona server stopped transcribing this meeting. Showing this iPhone's transcript. |
|  |  | zh-Hans | hub 已停止转写这场会议。显示这台 iPhone 的转写。 | Persona 服务器已停止转写这场会议。显示这台 iPhone 的转写。 |
|  |  | ja | ハブはこの会議の文字起こしを止めました。この iPhone の文字起こしを表示しています。 | Persona サーバーはこの会議の文字起こしを止めました。この iPhone の文字起こしを表示しています。 |
| `The hub stops reading this market. %lld extensions installed from it stay, but stop upgrading until the market is added again with the same address.` | extension market remove confirmation (Settings/ExtensionMarketModel.swift:320) | en:one | The hub stops reading this market. %1$lld extension installed from it stays, but stops upgrading until the market is added again with the same address. | The Persona server stops reading this market. %1$lld extension installed from it stays, but stops upgrading until the market is added again with the same address. |
|  |  | en:other | The hub stops reading this market. %1$lld extensions installed from it stay, but stop upgrading until the market is added again with the same address. | The Persona server stops reading this market. %1$lld extensions installed from it stay, but stop upgrading until the market is added again with the same address. |
|  |  | zh-Hans | hub 不再读这个市场。从它装的 %1$lld 个扩展留着，但不再升级，直到用同样的地址把市场加回来。 | Persona 服务器不再读这个市场。从它装的 %1$lld 个扩展留着，但不再升级，直到用同样的地址把市场加回来。 |
|  |  | ja | ハブはこのマーケットを読まなくなります。そこからインストールした%1$lld件の拡張機能は残りますが、同じアドレスでマーケットを追加し直すまでアップグレードされません。 | Persona サーバーはこのマーケットを読まなくなります。そこからインストールした%1$lld件の拡張機能は残りますが、同じアドレスでマーケットを追加し直すまでアップグレードされません。 |
| `The hub stops reading this market. Extensions installed from it stay, but stop upgrading until the market is added again with the same address.` | extension market remove confirmation (Settings/ExtensionMarketModel.swift:317) | en | The hub stops reading this market. Extensions installed from it stay, but stop upgrading until the market is added again with the same address. | The Persona server stops reading this market. Extensions installed from it stay, but stop upgrading until the market is added again with the same address. |
|  |  | zh-Hans | hub 不再读这个市场。从它装的扩展留着，但不再升级，直到用同样的地址把市场加回来。 | Persona 服务器不再读这个市场。从它装的扩展留着，但不再升级，直到用同样的地址把市场加回来。 |
|  |  | ja | ハブはこのマーケットを読まなくなります。そこからインストールした拡張機能は残りますが、同じアドレスでマーケットを追加し直すまでアップグレードされません。 | Persona サーバーはこのマーケットを読まなくなります。そこからインストールした拡張機能は残りますが、同じアドレスでマーケットを追加し直すまでアップグレードされません。 |
| `The hub stops reading this market. No installed extension came from it.` | extension market remove confirmation (Settings/ExtensionMarketModel.swift:319) | en | The hub stops reading this market. No installed extension came from it. | The Persona server stops reading this market. No installed extension came from it. |
|  |  | zh-Hans | hub 不再读这个市场。没有扩展是从它装的。 | Persona 服务器不再读这个市场。没有扩展是从它装的。 |
|  |  | ja | ハブはこのマーケットを読まなくなります。このマーケットからインストールした拡張機能はありません。 | Persona サーバーはこのマーケットを読まなくなります。このマーケットからインストールした拡張機能はありません。 |
| `The hub takes no more of this meeting's lines. Questions still work.` | meeting attendance state (Recording/MeetingAttendanceViews.swift:109, 115) | en | The hub takes no more of this meeting's lines. Questions still work. | The Persona server takes no more of this meeting's lines. Questions still work. |
|  |  | zh-Hans | hub 不再接收这场会议的句子了，提问照常可用。 | Persona 服务器不再接收这场会议的句子了，提问照常可用。 |
|  |  | ja | hub はこの会議の発言をこれ以上受け取りません。質問は引き続き使えます。 | Persona サーバーはこの会議の発言をこれ以上受け取りません。質問は引き続き使えます。 |
| `The hub this extension belongs to is disconnected. Nothing was done.` | extension widget action error toast (App/ExtensionSystemPresentation.swift:35) | en | The hub this extension belongs to is disconnected. Nothing was done. | The Persona server this extension belongs to is disconnected. Nothing was done. |
|  |  | zh-Hans | 这个扩展所属的 hub 已断开，未执行操作 | 这个扩展所属的 Persona 服务器已断开，未执行操作 |
|  |  | ja | この拡張機能のハブが切断されているため、操作は実行されませんでした | この拡張機能の Persona サーバーが切断されているため、操作は実行されませんでした |
| `The hub tries again with the next one. If it keeps failing, check the hub's log.` | Settings › Notifications push status advice (App/PushHealth.swift:135) | en | The hub tries again with the next one. If it keeps failing, check the hub's log. | The Persona server tries again with the next one. If it keeps failing, check the Persona server's log. |
|  |  | zh-Hans | 下一条会再试。一直不行就看 hub 的日志。 | 下一条会再试。一直不行就看 Persona 服务器的日志。 |
|  |  | ja | 次のプッシュでまた試します。失敗が続く場合は hub のログを確認してください。 | 次のプッシュでまた試します。失敗が続く場合は Persona サーバーのログを確認してください。 |
| `The hub updates itself when idle` | Settings hub update notice (Settings/HubUpdateViews.swift:838) | en | The hub updates itself when idle | The Persona server updates itself when idle |
|  |  | zh-Hans | hub 会在空闲时自动更新 | Persona 服务器会在空闲时自动更新 |
|  |  | ja | ハブはアイドル時に自動で更新されます | Persona サーバーはアイドル時に自動で更新されます |
| `The hub won't connect to this screen (the extension is off, or this device can view but not control)` | live screen connect error (Modules/ScreenShare/RFBClient.swift:585) | en | The hub won't connect to this screen (the extension is off, or this device can view but not control) | The Persona server won't connect to this screen (the extension is off, or this device can view but not control) |
|  |  | zh-Hans | hub 不让连这台的屏幕（扩展没开，或这台设备只能看不能操作） | Persona 服务器不让连这台的屏幕（扩展没开，或这台设备只能看不能操作） |
|  |  | ja | ハブがこの画面への接続を許可していません（拡張機能がオフか、このデバイスは表示のみで操作できません） | Persona サーバーがこの画面への接続を許可していません（拡張機能がオフか、このデバイスは表示のみで操作できません） |
| `The hub won't pass other people's words to this session. Questions still work.` | meeting attendance refusal (Recording/MeetingAttendanceViews.swift:114) | en | The hub won't pass other people's words to this session. Questions still work. | The Persona server won't pass other people's words to this session. Questions still work. |
|  |  | zh-Hans | hub 不会把别人的话转给这个会话，提问照常可用。 | Persona 服务器不会把别人的话转给这个会话，提问照常可用。 |
|  |  | ja | hub はほかの人の発言をこのセッションに渡しません。質問は引き続き使えます。 | Persona サーバーはほかの人の発言をこのセッションに渡しません。質問は引き続き使えます。 |
| `The hub writes it in the evening, and again once the day's recording ends.` | all-day recording page, recap waiting line (Recording/RecordingDayView.swift:256) | en | The hub writes it in the evening, and again once the day's recording ends. | The Persona server writes it in the evening, and again once the day's recording ends. |
|  |  | zh-Hans | hub 会在晚上写好，当天录音结束后再写一次。 | Persona 服务器会在晚上写好，当天录音结束后再写一次。 |
|  |  | ja | ハブが夜に作成し、その日の録音が終わったらもう一度作成します。 | Persona サーバーが夜に作成し、その日の録音が終わったらもう一度作成します。 |
| `The hub's address and HTTP port in the network on the other side of the tunnel. Change them in this extension's settings on the hub.` | Settings › Persona server › in-app tunnel, footer (Views/Settings/InAppTunnelView.swift:66) | en | The hub's address and HTTP port in the network on the other side of the tunnel. Change them in this extension's settings on the hub. | The Persona server's address and HTTP port in the network on the other side of the tunnel. Change them in this extension's settings on the Persona server. |
|  |  | zh-Hans | hub 在隧道那一侧网络里的地址和 HTTP 端口，在 hub 上这个扩展的设置里改。 | Persona 服务器在隧道那一侧网络里的地址和 HTTP 端口，在 Persona 服务器上这个扩展的设置里改。 |
|  |  | ja | トンネルの向こう側のネットワークでの hub のアドレスと HTTP ポートです。hub 上のこの拡張機能の設定で変更します。 | トンネルの向こう側のネットワークでの Persona サーバーのアドレスと HTTP ポートです。Persona サーバー上のこの拡張機能の設定で変更します。 |
| `The hub's address as seen from the SSH server. If the hub runs on that server, use 127.0.0.1:18660.` | Settings › Persona server › SSH tunnel, address footer (Views/Settings/SSHTunnelView.swift:117) | en | The hub's address as seen from the SSH server. If the hub runs on that server, use 127.0.0.1:18660. | The Persona server's address as seen from the SSH server. If the Persona server runs on that SSH server, use 127.0.0.1:18660. |
|  |  | zh-Hans | 从 SSH 服务器上看 hub 的地址。hub 就在这台服务器上时用 127.0.0.1:18660。 | 从 SSH 服务器上看 Persona 服务器的地址。Persona 服务器就在这台 SSH 服务器上时用 127.0.0.1:18660。 |
|  |  | ja | SSHサーバーから見たハブのアドレスです。ハブがそのサーバー上にある場合は127.0.0.1:18660を使います。 | SSHサーバーから見た Persona サーバーのアドレスです。Persona サーバーがそのSSHサーバー上にある場合は127.0.0.1:18660を使います。 |
| `The hub's address must be 1 to 255 bytes long` | Settings › Persona server › local proxy, connection error (App/SOCKS5.swift:42) | en | The hub's address must be 1 to 255 bytes long | The Persona server's address must be 1 to 255 bytes long |
|  |  | zh-Hans | hub 的地址长度要在 1 到 255 字节之间 | Persona 服务器的地址长度要在 1 到 255 字节之间 |
|  |  | ja | ハブのアドレスは1〜255バイトにしてください | Persona サーバーのアドレスは1〜255バイトにしてください |
| `The hub's avatar doesn't match Settings (the app failed to tell it)` | hidden Dynamic Island Diagnostics page (touch and hold in Settings › Notifications › Dynamic Island), verdict line (Views/Settings/IslandDiagnosticsView.swift:149) | en | The hub's avatar doesn't match Settings (the app failed to tell it) | The Persona server's avatar doesn't match Settings (the app failed to tell it) |
|  |  | zh-Hans | hub 记下的不是设置里的形象（App 告诉它时失败了） | Persona 服务器记下的不是设置里的形象（App 告诉它时失败了） |
|  |  | ja | ハブに記録されたアバターが設定と異なります（アプリからの通知に失敗しました） | Persona サーバーに記録されたアバターが設定と異なります（アプリからの通知に失敗しました） |
| `The hub's HTTP address as seen from the proxy. Leave it empty to use the paired address.` | Settings › Persona server › local proxy, address field footer (Views/Settings/LocalProxyView.swift:102) | en | The hub's HTTP address as seen from the proxy. Leave it empty to use the paired address. | The Persona server's HTTP address as seen from the proxy. Leave it empty to use the paired address. |
|  |  | zh-Hans | 从代理那边看到的 hub HTTP 地址。留空则用配对时的地址。 | 从代理那边看到的 Persona 服务器 HTTP 地址。留空则用配对时的地址。 |
|  |  | ja | プロキシから見たハブのHTTPアドレスです。空欄のままにするとペアリング時のアドレスを使います。 | プロキシから見た Persona サーバーのHTTPアドレスです。空欄のままにするとペアリング時のアドレスを使います。 |
| `The hub's own` | Settings › Assistants, how an assistant runs (Views/Settings/ManagersModel.swift:167) | en | The hub's own | Built into the Persona server |
|  |  | zh-Hans | hub 自己的 | Persona 服务器内置 |
|  |  | ja | ハブ内蔵 | Persona サーバー内蔵 |
| `The hub's speech service isn't ready, so meetings are transcribed on this iPhone until it is.` | meeting transcription settings note (Recording/MeetingTranscriptionViews.swift:266) | en | The hub's speech service isn't ready, so meetings are transcribed on this iPhone until it is. | The Persona server's speech service isn't ready, so meetings are transcribed on this iPhone until it is. |
|  |  | zh-Hans | hub 的语音服务还没准备好，在它准备好之前，会议在这台 iPhone 上转写。 | Persona 服务器的语音服务还没准备好，在它准备好之前，会议在这台 iPhone 上转写。 |
|  |  | ja | ハブの音声サービスの準備ができていないため、準備ができるまで会議はこの iPhone で文字起こしされます。 | Persona サーバーの音声サービスの準備ができていないため、準備ができるまで会議はこの iPhone で文字起こしされます。 |
| `The hub's transcript is final.` | meeting transcription details, state line (Recording/MeetingTranscriptionViews.swift:173) | en | The hub's transcript is final. | The Persona server's transcript is final. |
|  |  | zh-Hans | hub 的文字稿已定稿。 | Persona 服务器的文字稿已定稿。 |
|  |  | ja | ハブの文字起こしは確定しました。 | Persona サーバーの文字起こしは確定しました。 |
| `The hub's transcription wasn't ready when this meeting started.` | meeting transcription details, state line (Recording/MeetingTranscriptionViews.swift:169) | en | The hub's transcription wasn't ready when this meeting started. | The Persona server's transcription wasn't ready when this meeting started. |
|  |  | zh-Hans | 这场会议开始时，hub 的转写还没准备好。 | 这场会议开始时，Persona 服务器的转写还没准备好。 |
|  |  | ja | この会議が始まったとき、ハブの文字起こしは準備ができていませんでした。 | この会議が始まったとき、Persona サーバーの文字起こしは準備ができていませんでした。 |
| `The hub’s voice extension is too old to use here` | voice chat notice (Voice/VoiceNotes.swift:180) | en | The hub’s voice extension is too old to use here | The Persona server’s voice extension is too old to use here |
|  |  | zh-Hans | hub 的语音扩展太旧，这里用不了 | Persona 服务器的语音扩展太旧，这里用不了 |
|  |  | ja | ハブの音声拡張機能が古いため、ここでは使えません | Persona サーバーの音声拡張機能が古いため、ここでは使えません |
| `The key is stored encrypted on the hub and never sent back to clients.` | model launcher / provider key footer (Views/Settings/LauncherPresetViews.swift:43, ProviderWizardView.swift:491) | en | The key is stored encrypted on the hub and never sent back to clients. | The key is stored encrypted on the Persona server and never sent back to clients. |
|  |  | zh-Hans | Key 加密存在 hub，不会返回到客户端。 | Key 加密存在 Persona 服务器，不会返回到客户端。 |
|  |  | ja | Keyは暗号化されてハブに保存され、クライアントには返されません。 | Keyは暗号化されて Persona サーバーに保存され、クライアントには返されません。 |
| `The key is stored encrypted on the hub, handed to the computer only at launch, and never sent back to apps.` | provider wizard, key footer (Views/Settings/ProviderWizardView.swift:753) | en | The key is stored encrypted on the hub, handed to the computer only at launch, and never sent back to apps. | The key is stored encrypted on the Persona server, handed to the computer only at launch, and never sent back to apps. |
|  |  | zh-Hans | Key 加密存在 hub，启动时才交给那台电脑，不会返回到客户端。 | Key 加密存在 Persona 服务器，启动时才交给那台电脑，不会返回到客户端。 |
|  |  | ja | Keyは暗号化してハブに保存され、起動時にのみそのコンピューターへ渡され、クライアントには返されません。 | Keyは暗号化して Persona サーバーに保存され、起動時にのみそのコンピューターへ渡され、クライアントには返されません。 |
| `The key stored on the hub is deleted too. This can't be undone.` | delete model launcher confirmation (Views/Settings/ModelLaunchersView.swift:189) | en | The key stored on the hub is deleted too. This can't be undone. | The key stored on the Persona server is deleted too. This can't be undone. |
|  |  | zh-Hans | hub 里存的 Key 也一起删掉，不能恢复。 | Persona 服务器里存的 Key 也一起删掉，不能恢复。 |
|  |  | ja | ハブに保存されたKeyも削除されます。元に戻せません。 | Persona サーバーに保存されたKeyも削除されます。元に戻せません。 |
| `The Lark account is signed in through the Lark gateway on the hub machine. Chats share this account with the Inbox, so there's no need to sign in again.` | Settings › connectors Lark footer (Settings/ConnectorsViews.swift:623) | en | The Lark account is signed in through the Lark gateway on the hub machine. Chats share this account with the Inbox, so there's no need to sign in again. | The Lark account is signed in through the Lark gateway on the computer running the Persona server. Chats share this account with the Inbox, so there's no need to sign in again. |
|  |  | zh-Hans | 飞书账号在 hub 所在机器的飞书网关里登录，会话与收件箱共用这个账号，无需再次登录。 | 飞书账号在运行 Persona 服务器的电脑上的飞书网关里登录，会话与收件箱共用这个账号，无需再次登录。 |
|  |  | ja | LarkアカウントはハブのマシンのLarkゲートウェイでログインします。チャットは受信トレイとこのアカウントを共有するため、再ログインは不要です。 | Larkアカウントは Persona サーバーを動かしているコンピューターのLarkゲートウェイでログインします。チャットは受信トレイとこのアカウントを共有するため、再ログインは不要です。 |
| `The Lark gateway on the hub machine isn't signed in to Lark. Sign in to the Lark gateway again on that machine, then come back and retry.` | Inbox › Lark chats load problem (Inbox/Lark/LarkChatStates.swift:29) | en | The Lark gateway on the hub machine isn't signed in to Lark. Sign in to the Lark gateway again on that machine, then come back and retry. | The Lark gateway on the computer running the Persona server isn't signed in to Lark. Sign in to the Lark gateway again on that computer, then come back and retry. |
|  |  | zh-Hans | hub 所在机器上的飞书网关没有登录飞书。在那台机器上重新登录飞书网关，再回来重试。 | 运行 Persona 服务器的电脑上的飞书网关没有登录飞书。在那台电脑上重新登录飞书网关，再回来重试。 |
|  |  | ja | ハブのマシンのLarkゲートウェイがLarkにログインしていません。そのマシンでLarkゲートウェイに再ログインしてから、戻ってもう一度お試しください。 | Persona サーバーを動かしているコンピューターのLarkゲートウェイがLarkにログインしていません。そのコンピューターでLarkゲートウェイに再ログインしてから、戻ってもう一度お試しください。 |
| `The latest settings on the hub are read-only, so local edits can't be merged. Adopt the latest values to continue. [Integrations Conflict]` | integration editor, conflict notice (Features/Integrations/IntegrationEditorSheet.swift:216) | en | The latest settings on the hub are read-only, so local edits can't be merged. Adopt the latest values to continue. | The latest settings on the Persona server are read-only, so local edits can't be merged. Adopt the latest values to continue. |
|  |  | zh-Hans | Hub 上的最新设置已变为只读，无法合并本地修改。请采用最新值以继续。 | Persona 服务器上的最新设置已变为只读，无法合并本地修改。请采用最新值以继续。 |
|  |  | ja | ハブの最新設定は読み取り専用のため、ローカル編集を統合できません。最新の値を採用して続行してください。 | Persona サーバーの最新設定は読み取り専用のため、ローカル編集を統合できません。最新の値を採用して続行してください。 |
| `The minutes are the tape's. Nothing is written to your hub.` | meeting page bar, privacy note for a tape (Recording/MeetingPageBar.swift:408) | en | The minutes are the tape's. Nothing is written to your hub. | The minutes are the tape's. Nothing is written to your Persona server. |
|  |  | zh-Hans | 纪要是录带里的那份，不会写到 hub。 | 纪要是录带里的那份，不会写到 Persona 服务器。 |
|  |  | ja | 議事録はテープに記録されたものです。ハブには何も書き込みません。 | 議事録はテープに記録されたものです。Persona サーバーには何も書き込みません。 |
| `The missing audio goes to the hub once you're on Wi-Fi.` | meeting transcription details, upload line (Recording/MeetingTranscriptionViews.swift:185) | en | The missing audio goes to the hub once you're on Wi-Fi. | The missing audio goes to the Persona server once you're on Wi-Fi. |
|  |  | zh-Hans | 连上 Wi-Fi 后，缺少的音频会发给 hub。 | 连上 Wi-Fi 后，缺少的音频会发给 Persona 服务器。 |
|  |  | ja | Wi-Fi につながると、足りない音声がハブに送られます。 | Wi-Fi につながると、足りない音声が Persona サーバーに送られます。 |
| `The network is slow: the hub hasn't responded for several seconds. Waiting for it.` | connection status explanation under the title (Views/ConnectionTitle.swift:169) | en | The network is slow: the hub hasn't responded for several seconds. Waiting for it. | The network is slow: the Persona server hasn't responded for several seconds. Waiting for it. |
|  |  | zh-Hans | 网络很慢：hub 好几秒没有回应了，正在等它。 | 网络很慢：Persona 服务器好几秒没有回应了，正在等它。 |
|  |  | ja | ネットワークが遅くなっています。ハブから数秒間応答がないため、待機しています。 | ネットワークが遅くなっています。Persona サーバーから数秒間応答がないため、待機しています。 |
| `The proxy couldn't connect to %@ (%@). Check the hub's address as seen from the proxy.` | Settings › Persona server › local proxy, test error (Views/Settings/LocalProxyView.swift:253) | en | The proxy couldn't connect to %1$@ (%2$@). Check the hub's address as seen from the proxy. | The proxy couldn't connect to %1$@ (%2$@). Check the Persona server's address as seen from the proxy. |
|  |  | zh-Hans | 代理连不上 %1$@（%2$@）。检查从代理那边看到的 hub 地址。 | 代理连不上 %1$@（%2$@）。检查从代理那边看到的 Persona 服务器地址。 |
|  |  | ja | プロキシが%1$@に接続できませんでした（%2$@）。プロキシから見たハブのアドレスを確認してください。 | プロキシが%1$@に接続できませんでした（%2$@）。プロキシから見た Persona サーバーのアドレスを確認してください。 |
| `The proxy couldn't connect to the hub (%@)` | Settings › Persona server › local proxy, connection error (App/SOCKS5.swift:37) | en | The proxy couldn't connect to the hub (%1$@) | The proxy couldn't connect to the Persona server (%1$@) |
|  |  | zh-Hans | 代理连不上 hub（%1$@） | 代理连不上 Persona 服务器（%1$@） |
|  |  | ja | プロキシがハブに接続できませんでした（%1$@） | プロキシが Persona サーバーに接続できませんでした（%1$@） |
| `The push relay hasn't been set up for this app yet; its publisher has to do that. Or give the hub its own APNs key (apns.json).` | push health, what to do (Settings › Notifications and main screen; App/PushHealth.swift:157) | en | The push relay hasn't been set up for this app yet; its publisher has to do that. Or give the hub its own APNs key (apns.json). | The push relay hasn't been set up for this app yet; its publisher has to do that. Or give the Persona server its own APNs key (apns.json). |
|  |  | zh-Hans | 推送中继还没为这个 App 开通，需要发布方处理；或者给 hub 配上自己的 APNs key（apns.json）。 | 推送中继还没为这个 App 开通，需要发布方处理；或者给 Persona 服务器配上自己的 APNs key（apns.json）。 |
|  |  | ja | プッシュ中継がこの App 向けにまだ開通していません。発行元の対応が必要です。または hub に APNs キー（apns.json）を設定してください。 | プッシュ中継がこの App 向けにまだ開通していません。発行元の対応が必要です。または Persona サーバーに APNs キー（apns.json）を設定してください。 |
| `The recap needs a hub update.` | Apple Watch all-day recording screen (PersonaWatch/WatchAllDayView.swift:49) | en | The recap needs a hub update. | The recap needs a Persona server update. |
|  |  | zh-Hans | 当日回顾需要先更新 hub。 | 当日回顾需要先更新 Persona 服务器。 |
|  |  | ja | 1日のまとめにはハブのアップデートが必要です。 | 1日のまとめには Persona サーバーのアップデートが必要です。 |
| `The sharing address is set in the hub's configuration file. Change it there. [Agent Sharing]` | conversation sharing guidance (Features/AgentSharing/AgentSharingGuidance.swift:135) | en | The sharing address is set in the hub's configuration file. Change it there. | The sharing address is set in the Persona server's configuration file. Change it there. |
|  |  | zh-Hans | 分享地址由 Hub 配置文件指定，请在配置文件中修改。 | 分享地址由 Persona 服务器配置文件指定，请在配置文件中修改。 |
|  |  | ja | 共有アドレスはハブの設定ファイルで指定されています。設定ファイル側で変更してください。 | 共有アドレスは Persona サーバーの設定ファイルで指定されています。設定ファイル側で変更してください。 |
| `The sign-in is kept only in this extension's own folder on the hub.` | extension sign-in footer (Views/Settings/ExtensionAuthViews.swift:49) | en | The sign-in is kept only in this extension's own folder on the hub. | The sign-in is kept only in this extension's own folder on the Persona server. |
|  |  | zh-Hans | 登录凭据只存在 hub 上这个扩展自己的目录里。 | 登录凭据只存在 Persona 服务器上这个扩展自己的目录里。 |
|  |  | ja | ログイン情報は hub 上のこの拡張機能専用のフォルダにだけ保存されます。 | ログイン情報は Persona サーバー上のこの拡張機能専用のフォルダにだけ保存されます。 |
| `The template replaces your current draft. It isn't saved to the hub automatically.` | triage template picker (Views/Settings/ExtensionTriageTemplatePicker.swift:31) | en | The template replaces your current draft. It isn't saved to the hub automatically. | The template replaces your current draft. It isn't saved to the Persona server automatically. |
|  |  | zh-Hans | 现有草稿会被模板替换；不会自动保存到 hub。 | 现有草稿会被模板替换；不会自动保存到 Persona 服务器。 |
|  |  | ja | 現在の下書きはテンプレートで置き換えられます。ハブには自動保存されません。 | 現在の下書きはテンプレートで置き換えられます。Persona サーバーには自動保存されません。 |
| `The text goes to your Persona hub, which sends it to the AI model set up for the knowledge base and the main chat.` | all-day recording consent screen (Recording/RecordingDayConsentView.swift:46) | en | The text goes to your Persona hub, which sends it to the AI model set up for the knowledge base and the main chat. | The text goes to your Persona server, which sends it to the AI model set up for the knowledge base and the main chat. |
|  |  | zh-Hans | 文字会发到你的 Persona hub，再由它发给知识库和主对话所用的 AI 模型。 | 文字会发到你的 Persona 服务器，再由它发给知识库和主对话所用的 AI 模型。 |
|  |  | ja | テキストはPersonaハブに送られ、ハブがナレッジとメインチャットに設定されたAIモデルに送ります。 | テキストは Persona サーバーに送られ、Persona サーバーがナレッジとメインチャットに設定されたAIモデルに送ります。 |
| `The voice extension's protocol doesn't match. Upgrade the voice extension on the hub` | CarPlay voice screen (Modules/Voice/CarPlay/CarPlayVoiceScreen.swift:186) | en | The voice extension's protocol doesn't match. Upgrade the voice extension on the hub | The voice extension's protocol doesn't match. Upgrade the voice extension on the Persona server |
|  |  | zh-Hans | 语音扩展协议不匹配，请升级 hub 的语音扩展 | 语音扩展协议不匹配，请升级 Persona 服务器的语音扩展 |
|  |  | ja | 音声拡張機能のプロトコルが一致しません。ハブの音声拡張機能をアップグレードしてください | 音声拡張機能のプロトコルが一致しません。Persona サーバーの音声拡張機能をアップグレードしてください |
| `These run on their own on the hub machine. To stop one, switch it off in the list above. [Extensions Views a94cf8]` | Settings › Extensions, scheduled items footer (Views/Settings/ExtensionsViews.swift:690) | en | These run on their own on the hub machine. To stop one, switch it off in the list above. | These run on their own on the computer running the Persona server. To stop one, switch it off in the list above. |
|  |  | zh-Hans | 这些会在 hub 所在的机器上自动运行。要停止某一项，在上方列表中把它关掉。 | 这些会在运行 Persona 服务器的电脑上自动运行。要停止某一项，在上方列表中把它关掉。 |
|  |  | ja | これらはハブのマシンで自動的に実行されます。止めるには、上の一覧でオフにします。 | これらは Persona サーバーを動かしているコンピューターで自動的に実行されます。止めるには、上の一覧でオフにします。 |
| `These settings are read-only and managed in configuration files on the hub. [Integrations Editor]` | integration editor, read-only notice (Features/Integrations/IntegrationEditorSheet.swift:79) | en | These settings are read-only and managed in configuration files on the hub. | These settings are read-only and managed in configuration files on the Persona server. |
|  |  | zh-Hans | 这些设置为只读，由 Hub 上的配置文件管理。 | 这些设置为只读，由 Persona 服务器上的配置文件管理。 |
|  |  | ja | これらの設定は読み取り専用で、ハブの設定ファイルで管理されています。 | これらの設定は読み取り専用で、Persona サーバーの設定ファイルで管理されています。 |
| `This address is already used for published pages or previews on this hub. Choose another one. [Agent Sharing]` | conversation sharing guidance (Features/AgentSharing/AgentSharingGuidance.swift:131) | en | This address is already used for published pages or previews on this hub. Choose another one. | This address is already used for published pages or previews on this Persona server. Choose another one. |
|  |  | zh-Hans | 这个地址已被此 Hub 上的已发布页面或预览占用，请换一个地址。 | 这个地址已被此 Persona 服务器上的已发布页面或预览占用，请换一个地址。 |
|  |  | ja | このアドレスはこのハブの公開ページまたはプレビューですでに使われています。別のアドレスを選んでください。 | このアドレスはこの Persona サーバーの公開ページまたはプレビューですでに使われています。別のアドレスを選んでください。 |
| `This app is too old for this hub. Update it in TestFlight` | Settings › Persona server, update status (Views/Settings/HubUpdateViews.swift:834) | en | This app is too old for this hub. Update it in TestFlight | This app is too old for this Persona server. Update it in TestFlight |
|  |  | zh-Hans | App 版本太旧，配不上这个 hub：请到 TestFlight 更新 | App 版本太旧，配不上这台 Persona 服务器：请到 TestFlight 更新 |
|  |  | ja | アプリが古いため、このハブに対応していません。TestFlightで更新してください | アプリが古いため、この Persona サーバーに対応していません。TestFlightで更新してください |
| `This assistant doesn't keep saved prompts yet. Update the hub to use them.` | Settings › Saved prompts, unavailable state (Views/Settings/SavedPromptsView.swift:53) | en | This assistant doesn't keep saved prompts yet. Update the hub to use them. | This assistant doesn't keep saved prompts yet. Update the Persona server to use them. |
|  |  | zh-Hans | 这个助手还不支持常用提示词，更新它的 hub 后即可使用。 | 这个助手还不支持常用提示词，更新它的 Persona 服务器后即可使用。 |
|  |  | ja | このアシスタントはまだプロンプトの保存に対応していません。ハブを更新すると使えます。 | このアシスタントはまだプロンプトの保存に対応していません。Persona サーバーを更新すると使えます。 |
| `This assistant wasn't found on the hub. [Integrations Error]` | integrations error (Features/Integrations/IntegrationsPresentation.swift:325) | en | This assistant wasn't found on the hub. | This assistant wasn't found on the Persona server. |
|  |  | zh-Hans | 在 Hub 上未找到该助手。 | 在 Persona 服务器上未找到该助手。 |
|  |  | ja | このアシスタントはハブで見つかりませんでした。 | このアシスタントは Persona サーバーで見つかりませんでした。 |
| `This build has no push relay, and the hub has no APNs key of its own.` | push health reason (Settings › Notifications and main screen; App/PushHealth.swift:176) | en | This build has no push relay, and the hub has no APNs key of its own. | This build has no push relay, and the Persona server has no APNs key of its own. |
|  |  | zh-Hans | 这个版本没配推送中继，hub 也没有自己的 APNs key。 | 这个版本没配推送中继，Persona 服务器也没有自己的 APNs key。 |
|  |  | ja | このビルドにはプッシュ中継がなく、hub にも APNs キーがありません。 | このビルドにはプッシュ中継がなく、Persona サーバーにも APNs キーがありません。 |
| `This chat’s hub isn’t paired` | voice chat notice (Voice/VoiceNotes.swift:184) | en | This chat’s hub isn’t paired | This chat’s Persona server isn’t paired |
|  |  | zh-Hans | 这个对话的 hub 没有配对 | 这个对话的 Persona 服务器没有配对 |
|  |  | ja | このチャットのハブがペアリングされていません | このチャットの Persona サーバーがペアリングされていません |
| `This computer connects to the hub through Persona Link.` | computer detail, connection line (Views/Machines/MachineDetailView.swift:478) | en | This computer connects to the hub through Persona Link. | This computer connects to the Persona server through Persona Link. |
|  |  | zh-Hans | 这台电脑经 Persona Link 连到 hub。 | 这台电脑经 Persona Link 连到 Persona 服务器。 |
|  |  | ja | このコンピュータは Persona Link で hub に接続しています。 | このコンピューターは Persona Link で Persona サーバーに接続しています。 |
| `This computer is already confirmed. To pair it again, use the hub's admin page.` | Add computer, error (Views/Machines/AddComputerView.swift:121) | en | This computer is already confirmed. To pair it again, use the hub's admin page. | This computer is already confirmed. To pair it again, use the Persona server's admin page. |
|  |  | zh-Hans | 这台电脑已经确认过了。要给它重新配对，到 hub 的管理界面里做。 | 这台电脑已经确认过了。要给它重新配对，到 Persona 服务器的管理界面里做。 |
|  |  | ja | このコンピュータはすでに確認済みです。もう一度ペアリングするには、hub の管理画面で行ってください。 | このコンピューターはすでに確認済みです。もう一度ペアリングするには、Persona サーバーの管理画面で行ってください。 |
| `This device can only view on your hub, so it can't send items.` | Shortcuts / notification action error (Intents/HandleNotificationIntent.swift:204) | en | This device can only view on your hub, so it can't send items. | This device can only view on your Persona server, so it can't send items. |
|  |  | zh-Hans | 这台设备在你的 hub 上只能查看，不能发送内容。 | 这台设备在你的 Persona 服务器上只能查看，不能发送内容。 |
|  |  | ja | このデバイスは hub で閲覧のみのため、項目を送れません。 | このデバイスは Persona サーバーで閲覧のみのため、項目を送れません。 |
| `This extension action is unavailable. Open Persona to sync the selected hub.` | Shortcuts extension-action error (Shared/RunExtensionActionIntent.swift:101) | en | This extension action is unavailable. Open Persona to sync the selected hub. | This extension action is unavailable. Open Persona to sync the selected Persona server. |
|  |  | zh-Hans | 此扩展操作不可用，请打开 Persona 同步所选 hub。 | 此扩展操作不可用，请打开 Persona 同步所选 Persona 服务器。 |
|  |  | ja | この拡張アクションは利用できません。Persona を開いて選択したハブを同期してください。 | この拡張アクションは利用できません。Persona を開いて選択した Persona サーバーを同期してください。 |
| `This extension wasn't installed from this market. Uninstall it in the hub's admin page (/admin) or on the hub machine.` | extension market, extension detail (Views/Settings/ExtensionMarketViews.swift:389) | en | This extension wasn't installed from this market. Uninstall it in the hub's admin page (/admin) or on the hub machine. | This extension wasn't installed from this market. Uninstall it in the Persona server's admin page (/admin) or on the computer running the Persona server. |
|  |  | zh-Hans | 这个扩展不是从这个市场装的，在 hub 的管理界面（/admin）或 hub 所在的机器上卸载。 | 这个扩展不是从这个市场装的，在 Persona 服务器的管理界面（/admin）或运行 Persona 服务器的电脑上卸载。 |
|  |  | ja | この拡張機能はこのマーケットからインストールされていません。ハブの管理画面（/admin）かハブのマシンでアンインストールしてください。 | この拡張機能はこのマーケットからインストールされていません。Persona サーバーの管理画面（/admin）か、Persona サーバーを動かしているコンピューターでアンインストールしてください。 |
| `This hub already has this address.` | Settings › Persona server › addresses, add-address error (Views/Settings/HubAddressesView.swift:135) | en | This hub already has this address. | This Persona server already has this address. |
|  |  | zh-Hans | 这台 hub 已经有这个地址了。 | 这台 Persona 服务器已经有这个地址了。 |
|  |  | ja | このハブにはすでにこのアドレスがあります。 | この Persona サーバーにはすでにこのアドレスがあります。 |
| `This hub can read sidebar order, but saving changes isn't supported on this version.` | Settings › sidebar pages, notice (Features/NavigationSchedules/SidebarPagesSettingsView.swift:164) | en | This hub can read sidebar order, but saving changes isn't supported on this version. | This Persona server can read sidebar order, but saving changes isn't supported on this version. |
|  |  | zh-Hans | 当前 Hub 可读取侧边栏排列，但暂不支持保存修改。 | 当前 Persona 服务器可读取侧边栏排列，但暂不支持保存修改。 |
|  |  | ja | このハブはサイドバーの並び順を読み取れますが、このバージョンでは変更の保存に対応していません。 | この Persona サーバーはサイドバーの並び順を読み取れますが、このバージョンでは変更の保存に対応していません。 |
| `This hub can't answer during meetings yet. Update the hub, then try again.` | meeting Ask, error (Recording/MeetingAsk.swift:236) | en | This hub can't answer during meetings yet. Update the hub, then try again. | This Persona server can't answer during meetings yet. Update the Persona server, then try again. |
|  |  | zh-Hans | 这个 hub 还不能在会议中回答。更新 hub 后再试。 | 这台 Persona 服务器还不能在会议中回答。更新 Persona 服务器后再试。 |
|  |  | ja | この hub はまだ会議中に答えられません。hub を更新してからもう一度お試しください。 | この Persona サーバーはまだ会議中に答えられません。Persona サーバーを更新してからもう一度お試しください。 |
| `This hub can't answer this startup question yet.` | startup question error in a task (App/StartContinue.swift:10, App/TasksStore.swift:813) | en | This hub can't answer this startup question yet. | This Persona server can't answer this startup question yet. |
|  |  | zh-Hans | 这个 hub 还不能回答启动时的问题。 | 这台 Persona 服务器还不能回答启动时的问题。 |
|  |  | ja | この hub ではまだ起動時の質問に回答できません。 | この Persona サーバーではまだ起動時の質問に回答できません。 |
| `This hub can't attach a whole group yet. Update the hub and try again.` | to-dos, attach-group error (App/TodoStore.swift:1257) | en | This hub can't attach a whole group yet. Update the hub and try again. | This Persona server can't attach a whole group yet. Update the Persona server and try again. |
|  |  | zh-Hans | 这台 hub 还不支持整组挂，升级 hub 后再试 | 这台 Persona 服务器还不支持整组挂，升级 Persona 服务器后再试 |
|  |  | ja | このハブはまだグループ単位の割り当てに対応していません。ハブを更新してからもう一度お試しください。 | この Persona サーバーはまだグループ単位の割り当てに対応していません。Persona サーバーを更新してからもう一度お試しください。 |
| `This hub can't change answers yet. Update the hub first` | delegated question, change-answer error (Shared/Delegated.swift:261) | en | This hub can't change answers yet. Update the hub first | This Persona server can't change answers yet. Update the Persona server first |
|  |  | zh-Hans | 这个 hub 还不支持改答，先更新 hub | 这台 Persona 服务器还不支持改答，先更新 Persona 服务器 |
|  |  | ja | このハブはまだ回答の変更に対応していません。先にハブを更新してください | この Persona サーバーはまだ回答の変更に対応していません。先に Persona サーバーを更新してください |
| `This hub can't follow meetings, so Persona stopped attending this one.` | meeting attendance status (Recording/MeetingAttendanceViews.swift:107) | en | This hub can't follow meetings, so Persona stopped attending this one. | This Persona server can't follow meetings, so Persona stopped attending this one. |
|  |  | zh-Hans | 这个 hub 跟不了会议，Persona 已不再参加这场。 | 这台 Persona 服务器跟不了会议，Persona 已不再参加这场。 |
|  |  | ja | この hub は会議を追えないため、Persona はこの会議への参加をやめました。 | この Persona サーバーは会議を追えないため、Persona はこの会議への参加をやめました。 |
| `This hub can't host avatars yet. Update the hub and check again.` | Settings › Avatar, error (Persona/PersonaStore.swift:465) | en | This hub can't host avatars yet. Update the hub and check again. | This Persona server can't host avatars yet. Update the Persona server and check again. |
|  |  | zh-Hans | 这个 hub 还不能放形象：更新 hub 后再看 | 这台 Persona 服务器还不能放形象：更新 Persona 服务器后再看 |
|  |  | ja | このハブはまだアバターに対応していません。ハブを更新してから確認してください。 | この Persona サーバーはまだアバターに対応していません。Persona サーバーを更新してから確認してください。 |
| `This hub can't open import links yet. Update the hub to open them.` | model launchers, import-link note (Views/Settings/ModelLaunchersView.swift:352,367) | en | This hub can't open import links yet. Update the hub to open them. | This Persona server can't open import links yet. Update the Persona server to open them. |
|  |  | zh-Hans | 这个 hub 还无法打开导入链接，请更新 hub 后再试。 | 这台 Persona 服务器还无法打开导入链接，请更新 Persona 服务器后再试。 |
|  |  | ja | このハブではまだインポートリンクを開けません。ハブを更新してからもう一度お試しください。 | この Persona サーバーではまだインポートリンクを開けません。Persona サーバーを更新してからもう一度お試しください。 |
| `This hub can't start it on another launcher yet. Update Persona on the hub, or Retry.` | task retry toast (App/TasksStore.swift:788) | en | This hub can't start it on another launcher yet. Update Persona on the hub, or Retry. | This Persona server can't start it on another launcher yet. Update the Persona server, or Retry. |
|  |  | zh-Hans | hub 还不能换启动器重试。请先更新 hub 上的 Persona，或者直接重试。 | Persona 服务器还不能换启动器重试。请先更新 Persona 服务器，或者直接重试。 |
|  |  | ja | このハブはまだ別のランチャーで再試行できません。ハブの Persona を更新するか、そのまま再試行してください。 | この Persona サーバーはまだ別のランチャーで再試行できません。Persona サーバーを更新するか、そのまま再試行してください。 |
| `This hub can't take part in meetings right now. The recording goes on as usual.` | meeting Ask / meeting page notice (Recording/MeetingAsk.swift:203, MeetingPage.swift:378) | en | This hub can't take part in meetings right now. The recording goes on as usual. | This Persona server can't take part in meetings right now. The recording goes on as usual. |
|  |  | zh-Hans | 这个 hub 现在无法参与会议。录音照常进行。 | 这台 Persona 服务器现在无法参与会议。录音照常进行。 |
|  |  | ja | このハブは今、会議に参加できません。録音はそのまま続きます。 | この Persona サーバーは今、会議に参加できません。録音はそのまま続きます。 |
| `This hub can't take questions about this meeting right now.` | meeting page bar (Recording/MeetingPageBar.swift:195) | en | This hub can't take questions about this meeting right now. | This Persona server can't take questions about this meeting right now. |
|  |  | zh-Hans | 这个 hub 现在无法接受关于这场会议的提问。 | 这台 Persona 服务器现在无法接受关于这场会议的提问。 |
|  |  | ja | このハブは今、この会議についての質問を受け付けられません。 | この Persona サーバーは今、この会議についての質問を受け付けられません。 |
| `This hub does not support deleting this scheme yet. Update the hub and try again.` | Settings › Model schemes, error (Views/Settings/ModelProfilesModel.swift:1017) | en | This hub does not support deleting this scheme yet. Update the hub and try again. | This Persona server does not support deleting this scheme yet. Update the Persona server and try again. |
|  |  | zh-Hans | 当前 Hub 尚不支持删除此方案，请升级 Hub 后重试。 | 当前 Persona 服务器尚不支持删除此方案，请升级 Persona 服务器后重试。 |
|  |  | ja | このハブはこのスキームの削除にまだ対応していません。ハブを更新してお試しください。 | この Persona サーバーはこのスキームの削除にまだ対応していません。Persona サーバーを更新してお試しください。 |
| `This hub does not support permanent deletion yet. Update the hub and try again. [Web Publishing]` | published pages, delete error (Views/WebPublishing/WebPublishingText.swift:317) | en | This hub does not support permanent deletion yet. Update the hub and try again. | This Persona server does not support permanent deletion yet. Update the Persona server and try again. |
|  |  | zh-Hans | 当前中心暂不支持永久删除，请升级中心后再试。 | 当前 Persona 服务器暂不支持永久删除，请升级 Persona 服务器后再试。 |
|  |  | ja | このハブはまだ完全削除に対応していません。ハブを更新してから再度お試しください。 | この Persona サーバーはまだ完全削除に対応していません。Persona サーバーを更新してから再度お試しください。 |
| `This hub does not support turning off the active scheme yet. Update the hub and try again.` | Settings › Model schemes, error (Views/Settings/ModelProfilesModel.swift:982) | en | This hub does not support turning off the active scheme yet. Update the hub and try again. | This Persona server does not support turning off the active scheme yet. Update the Persona server and try again. |
|  |  | zh-Hans | 当前 Hub 尚不支持停用使用中的方案，请升级 Hub 后重试。 | 当前 Persona 服务器尚不支持停用使用中的方案，请升级 Persona 服务器后重试。 |
|  |  | ja | このハブは使用中スキームのオフにまだ対応していません。ハブを更新してお試しください。 | この Persona サーバーは使用中スキームのオフにまだ対応していません。Persona サーバーを更新してお試しください。 |
| `This hub doesn't have a Mac yet.` | integration / extension setting that picks a Mac, empty list (Features/Integrations/IntegrationEditorSheet.swift:1141, Views/Settings/ExtensionsViews.swift:990) | en | This hub doesn't have a Mac yet. | This Persona server doesn't have a Mac yet. |
|  |  | zh-Hans | 这个 hub 上还没有 Mac。 | 这台 Persona 服务器上还没有 Mac。 |
|  |  | ja | このハブにはまだMacがありません。 | この Persona サーバーにはまだMacがありません。 |
| `This hub doesn't have any machines yet.` | integration / extension setting that picks a computer, empty list (Features/Integrations/IntegrationEditorSheet.swift:1142, Views/Settings/ExtensionsViews.swift:990) | en | This hub doesn't have any machines yet. | This Persona server doesn't have any computers yet. |
|  |  | zh-Hans | 这个 hub 上还没有机器。 | 这台 Persona 服务器上还没有电脑。 |
|  |  | ja | このハブにはまだマシンがありません。 | この Persona サーバーにはまだコンピューターがありません。 |
| `This hub doesn't have the knowledge selection yet. Update the hub, then choose here what it keeps.` | Settings › Knowledge selection (Views/Settings/KnowledgeSelectionView.swift:120) | en | This hub doesn't have the knowledge selection yet. Update the hub, then choose here what it keeps. | This Persona server doesn't have the knowledge selection yet. Update the Persona server, then choose here what it keeps. |
|  |  | zh-Hans | 这个 hub 还不支持知识库选择。更新 hub 后，就能在这里选择保存哪些内容。 | 这台 Persona 服务器还不支持知识库选择。更新 Persona 服务器后，就能在这里选择保存哪些内容。 |
|  |  | ja | このハブはまだナレッジの選択に対応していません。ハブを更新すると、ここで保存する内容を選べます。 | この Persona サーバーはまだナレッジの選択に対応していません。Persona サーバーを更新すると、ここで保存する内容を選べます。 |
| `This hub doesn't list any channels yet.` | Settings › Channels, empty state (Views/Settings/ChannelsViews.swift:81) | en | This hub doesn't list any channels yet. | This Persona server doesn't list any channels yet. |
|  |  | zh-Hans | 这个 hub 还没列出任何渠道。 | 这台 Persona 服务器还没列出任何渠道。 |
|  |  | ja | このハブにはまだチャネルがありません。 | この Persona サーバーにはまだチャネルがありません。 |
| `This hub doesn't support it yet. Update the hub to use it.` | Settings › Agent, unsupported setting (Views/Settings/SettingsAgentView.swift:82) | en | This hub doesn't support it yet. Update the hub to use it. | This Persona server doesn't support it yet. Update the Persona server to use it. |
|  |  | zh-Hans | 这个 hub 还不支持此设置，更新 hub 后可用。 | 这台 Persona 服务器还不支持此设置，更新 Persona 服务器后可用。 |
|  |  | ja | この hub はまだ対応していません。hub を更新すると使えます。 | この Persona サーバーはまだ対応していません。Persona サーバーを更新すると使えます。 |
| `This hub doesn't support logging water yet. Update the hub first.` | Log Water shortcut error (Shared/LogWaterIntent.swift:67) | en | This hub doesn't support logging water yet. Update the hub first. | This Persona server doesn't support logging water yet. Update the Persona server first. |
|  |  | zh-Hans | 先更新 hub，再记水量。 | 先更新 Persona 服务器，再记水量。 |
|  |  | ja | 先にハブをアップデートしてから水分を記録してください。 | 先に Persona サーバーをアップデートしてから水分を記録してください。 |
| `This hub doesn't support model configuration by category yet. Update the server first.` | Settings › Models, error (Views/Settings/ModelConfigurationModel.swift:569,582) | en | This hub doesn't support model configuration by category yet. Update the server first. | This Persona server doesn't support model configuration by category yet. Update the Persona server first. |
|  |  | zh-Hans | hub 尚不支持四类模型配置，请先更新服务器。 | Persona 服务器尚不支持四类模型配置，请先更新 Persona 服务器。 |
|  |  | ja | このハブはカテゴリ別のモデル設定にまだ対応していません。先にサーバーを更新してください。 | この Persona サーバーはカテゴリ別のモデル設定にまだ対応していません。先に Persona サーバーを更新してください。 |
| `This hub doesn't support rewinding yet. Update it first.` | chat rewind error (Views/Chat/Rewind.swift:182) | en | This hub doesn't support rewinding yet. Update it first. | This Persona server doesn't support rewinding yet. Update it first. |
|  |  | zh-Hans | 这个 hub 还不支持回退，需要更新 | 这台 Persona 服务器还不支持回退，需要更新 |
|  |  | ja | このハブはまだ巻き戻しに対応していません。アップデートが必要です | この Persona サーバーはまだ巻き戻しに対応していません。アップデートが必要です |
| `This hub doesn't support session triage yet. Update the hub, then turn it on here.` | Settings › Session triage (Views/Settings/TriageSettingsView.swift:21) | en | This hub doesn't support session triage yet. Update the hub, then turn it on here. | This Persona server doesn't support session triage yet. Update the Persona server, then turn it on here. |
|  |  | zh-Hans | 这台 hub 还不支持会话分诊，更新 hub 后再来打开 | 这台 Persona 服务器还不支持会话分诊，更新 Persona 服务器后再来打开 |
|  |  | ja | このハブはまだセッションのトリアージに対応していません。ハブをアップデートしてからオンにしてください | この Persona サーバーはまだセッションのトリアージに対応していません。Persona サーバーをアップデートしてからオンにしてください |
| `This hub doesn't support switching Agent engines yet.` | Agent engine switch error (Views/Chat/AgentSwitchCoordinator.swift:105) | en | This hub doesn't support switching Agent engines yet. | This Persona server doesn't support switching Agent engines yet. |
|  |  | zh-Hans | 当前 Hub 尚不支持切换 Agent 引擎。 | 当前 Persona 服务器尚不支持切换 Agent 引擎。 |
|  |  | ja | この Hub はまだ Agent エンジンの切り替えに対応していません。 | この Persona サーバーはまだ Agent エンジンの切り替えに対応していません。 |
| `This hub doesn't support synced sidebar arrangement yet. Showing the default order.` | Settings › sidebar pages, notice (Features/NavigationSchedules/SidebarPagesSettingsView.swift:152) | en | This hub doesn't support synced sidebar arrangement yet. Showing the default order. | This Persona server doesn't support synced sidebar arrangement yet. Showing the default order. |
|  |  | zh-Hans | 当前 Hub 暂不支持侧边栏同步排列，已按默认顺序显示。 | 当前 Persona 服务器暂不支持侧边栏同步排列，已按默认顺序显示。 |
|  |  | ja | このハブはサイドバー配置の同期にまだ対応していません。デフォルト順で表示しています。 | この Persona サーバーはサイドバー配置の同期にまだ対応していません。デフォルト順で表示しています。 |
| `This hub doesn't support Tell Health yet. Update the hub first.` | Tell Health shortcut error (Shared/TellHealthIntent.swift:57) | en | This hub doesn't support Tell Health yet. Update the hub first. | This Persona server doesn't support Tell Health yet. Update the Persona server first. |
|  |  | zh-Hans | 这台中枢还不支持“告诉健康”，请先更新中枢。 | 这台 Persona 服务器还不支持“告诉健康”，请先更新 Persona 服务器。 |
|  |  | ja | このハブはまだ「ヘルスケアに伝える」に対応していません。先にハブを更新してください。 | この Persona サーバーはまだ「ヘルスケアに伝える」に対応していません。先に Persona サーバーを更新してください。 |
| `This hub doesn't support to-dos yet. Update the hub first.` | Add To-do shortcut error (Intents/AddTodoIntent.swift:60) | en | This hub doesn't support to-dos yet. Update the hub first. | This Persona server doesn't support to-dos yet. Update the Persona server first. |
|  |  | zh-Hans | hub 的版本还不支持待办，先更新 hub。 | Persona 服务器的版本还不支持待办，先更新 Persona 服务器。 |
|  |  | ja | このハブはまだToDoに対応していません。先にハブを更新してください。 | この Persona サーバーはまだToDoに対応していません。先に Persona サーバーを更新してください。 |
| `This hub doesn't support unified model configuration yet. Update the server first.` | Settings › Models, error (Views/Settings/ModelConfigurationModel.swift:646) | en | This hub doesn't support unified model configuration yet. Update the server first. | This Persona server doesn't support unified model configuration yet. Update the Persona server first. |
|  |  | zh-Hans | hub 尚不支持统一模型配置，请先更新服务器。 | Persona 服务器尚不支持统一模型配置，请先更新 Persona 服务器。 |
|  |  | ja | このハブは統一モデル設定にまだ対応していません。先にサーバーを更新してください。 | この Persona サーバーは統一モデル設定にまだ対応していません。先に Persona サーバーを更新してください。 |
| `This hub doesn't take meeting photos.` | meeting photos error (Recording/MeetingPhotos.swift:502) | en | This hub doesn't take meeting photos. | This Persona server doesn't take meeting photos. |
|  |  | zh-Hans | 这个 hub 不支持会议照片。 | 这台 Persona 服务器不支持会议照片。 |
|  |  | ja | このハブは会議の写真に対応していません。 | この Persona サーバーは会議の写真に対応していません。 |
| `This hub doesn't update itself.` | Settings › Persona server, update section (Views/Settings/HubUpdateViews.swift:491) | en | This hub doesn't update itself. | This Persona server doesn't update itself. |
|  |  | zh-Hans | 这个 hub 不会自己更新。 | 这台 Persona 服务器不会自己更新。 |
|  |  | ja | このハブは自動で更新されません。 | この Persona サーバーは自動で更新されません。 |
| `This hub doesn't update itself: %@.` | Settings › Persona server, update section (Views/Settings/HubUpdateViews.swift:491) | en | This hub doesn't update itself: %1$@. | This Persona server doesn't update itself: %1$@. |
|  |  | zh-Hans | 这个 hub 不会自己更新：%1$@。 | 这台 Persona 服务器不会自己更新：%1$@。 |
|  |  | ja | このハブは自動で更新されません：%1$@。 | この Persona サーバーは自動で更新されません：%1$@。 |
| `This hub doesn't write day recaps yet. The day's text stays on this iPhone until it's updated.` | all-day recording page, notice (Recording/RecordingDayView.swift:263,875) | en | This hub doesn't write day recaps yet. The day's text stays on this iPhone until it's updated. | This Persona server doesn't write day recaps yet. The day's text stays on this iPhone until it's updated. |
|  |  | zh-Hans | 这个 hub 还不会写当日回顾。在它更新之前，当天的文字会留在这台 iPhone 上。 | 这台 Persona 服务器还不会写当日回顾。在它更新之前，当天的文字会留在这台 iPhone 上。 |
|  |  | ja | このハブはまだ1日のまとめを作成できません。アップデートされるまで、その日のテキストはこのiPhoneに保存されます。 | この Persona サーバーはまだ1日のまとめを作成できません。アップデートされるまで、その日のテキストはこのiPhoneに保存されます。 |
| `This hub doesn't write meeting minutes yet. They come after it's updated.` | recording minutes page (Recording/RecordingMinutesView.swift:364) | en | This hub doesn't write meeting minutes yet. They come after it's updated. | This Persona server doesn't write meeting minutes yet. They come after it's updated. |
|  |  | zh-Hans | 这台 hub 还不会整理会议纪要，更新后就有了。 | 这台 Persona 服务器还不会整理会议纪要，更新后就有了。 |
|  |  | ja | このhubはまだ議事録を作成できません。更新すると作成されます。 | この Persona サーバーはまだ議事録を作成できません。更新すると作成されます。 |
| `This hub has more than one person, and nobody is recorded for this conversation yet. [Agent Sharing]` | conversation sharing guidance, why (Features/AgentSharing/AgentSharingGuidance.swift:24) | en | This hub has more than one person, and nobody is recorded for this conversation yet. | This Persona server has more than one person, and nobody is recorded for this conversation yet. |
|  |  | zh-Hans | 这个 Hub 有多人使用，且这段对话尚未记录归属人。 | 这台 Persona 服务器有多人使用，且这段对话尚未记录归属人。 |
|  |  | ja | このハブは複数人で利用されており、この会話の持ち主がまだ記録されていません。 | この Persona サーバーは複数人で利用されており、この会話の持ち主がまだ記録されていません。 |
| `This hub has more than one person, and nobody is recorded for this conversation yet. Ask the person who manages this hub to assign it under Hub Admin › Sharing. [Agent Sharing]` | conversation sharing, error and next step (Features/AgentSharing/AgentSharingGuidance.swift:94,190) | en | This hub has more than one person, and nobody is recorded for this conversation yet. Ask the person who manages this hub to assign it under Hub Admin › Sharing. | This Persona server has more than one person, and nobody is recorded for this conversation yet. Ask the person who manages this Persona server to assign it under Server admin › Sharing. |
|  |  | zh-Hans | 这个 Hub 有多人使用，且这段对话尚未记录归属人。请管理这个 Hub 的人在 Hub Admin › Sharing 中指派归属。 | 这台 Persona 服务器有多人使用，且这段对话尚未记录归属人。请管理这台 Persona 服务器的人在「服务器管理 › 会话分享」中指派归属。 |
|  |  | ja | このハブは複数人で利用されており、この会話の持ち主がまだ記録されていません。ハブの管理者に Hub Admin › Sharing で割り当ててもらってください。 | この Persona サーバーは複数人で利用されており、この会話の持ち主がまだ記録されていません。Persona サーバーの管理者に「サーバー管理 › 会話共有」で割り当ててもらってください。 |
| `This hub has more than one person, so a new device needs approval. [Agent Sharing]` | conversation sharing guidance, why (Features/AgentSharing/AgentSharingGuidance.swift:31) | en | This hub has more than one person, so a new device needs approval. | This Persona server has more than one person, so a new device needs approval. |
|  |  | zh-Hans | 这个 Hub 有多人使用，新设备需要先获得批准。 | 这台 Persona 服务器有多人使用，新设备需要先获得批准。 |
|  |  | ja | このハブは複数人で利用されているため、新しいデバイスには承認が必要です。 | この Persona サーバーは複数人で利用されているため、新しいデバイスには承認が必要です。 |
| `This hub has more than one person, so a new device needs approval. Ask the person who manages this hub to allow it under Hub Admin › Devices. [Agent Sharing]` | conversation sharing, error and next step (Features/AgentSharing/AgentSharingGuidance.swift:88,192) | en | This hub has more than one person, so a new device needs approval. Ask the person who manages this hub to allow it under Hub Admin › Devices. | This Persona server has more than one person, so a new device needs approval. Ask the person who manages this Persona server to allow it under Server admin › Devices. |
|  |  | zh-Hans | 这个 Hub 有多人使用，新设备需要先获得批准。请管理这个 Hub 的人在 Hub Admin › Devices 中允许这台设备。 | 这台 Persona 服务器有多人使用，新设备需要先获得批准。请管理这台 Persona 服务器的人在「服务器管理 › 设备」中允许这台设备。 |
|  |  | ja | このハブは複数人で利用されているため、新しいデバイスには承認が必要です。ハブの管理者に Hub Admin › Devices で許可してもらってください。 | この Persona サーバーは複数人で利用されているため、新しいデバイスには承認が必要です。Persona サーバーの管理者に「サーバー管理 › デバイス」で許可してもらってください。 |
| `This hub has no tunnel` | Settings › Persona server › in-app tunnel, empty-state title (Views/Settings/InAppTunnelView.swift:29) | en | This hub has no tunnel | This Persona server has no tunnel |
|  |  | zh-Hans | 这台 hub 没有内网隧道 | 这台 Persona 服务器没有内网隧道 |
|  |  | ja | この hub にはトンネルがありません | この Persona サーバーにはトンネルがありません |
| `This hub is a member of a group. Add computers on the group's central hub.` | Add computer, error (Views/Machines/AddComputerView.swift:119) | en | This hub is a member of a group. Add computers on the group's central hub. | This Persona server is a member of a group. Add computers on the group's primary Persona server. |
|  |  | zh-Hans | 这台 hub 是组里的成员，到中心 hub 上添加电脑。 | 这台 Persona 服务器是组里的成员，到中心 Persona 服务器上添加电脑。 |
|  |  | ja | この hub はグループのメンバーです。中心の hub でコンピュータを追加してください。 | この Persona サーバーはグループのメンバーです。メインの Persona サーバーでコンピューターを追加してください。 |
| `This hub is already paired. Connecting again refreshes this device's pairing.` | pairing confirmation (App/PairConfirmation.swift:48) | en | This hub is already paired. Connecting again refreshes this device's pairing. | This Persona server is already paired. Connecting again refreshes this device's pairing. |
|  |  | zh-Hans | 这台 hub 已经配对过，再连接一次会刷新这台设备的配对。 | 这台 Persona 服务器已经配对过，再连接一次会刷新这台设备的配对。 |
|  |  | ja | このハブはペアリング済みです。もう一度接続すると、このデバイスのペアリングが更新されます。 | この Persona サーバーはペアリング済みです。もう一度接続すると、このデバイスのペアリングが更新されます。 |
| `This hub is behind Cloudflare Access and needs a service token` | pairing / Cloudflare Access error (Packages/PersonaWire/Sources/PersonaWire/CloudflareAccess.swift:102) | en | This hub is behind Cloudflare Access and needs a service token | This Persona server is behind Cloudflare Access and needs a service token |
|  |  | zh-Hans | 这台 hub 在 Cloudflare Access 后面，需要服务令牌 | 这台 Persona 服务器在 Cloudflare Access 后面，需要服务令牌 |
|  |  | ja | このハブは Cloudflare Access の背後にあり、サービストークンが必要です | この Persona サーバーは Cloudflare Access の背後にあり、サービストークンが必要です |
| `This hub is currently using a private network address. People outside your network won't be able to open links until you set a public internet address that reaches this hub. [Agent Sharing]` | conversation sharing panel, private-address notice (Features/AgentSharing/AgentSharingComponents.swift:496) | en | This hub is currently using a private network address. People outside your network won't be able to open links until you set a public internet address that reaches this hub. | This Persona server is currently using a private network address. People outside your network won't be able to open links until you set a public internet address that reaches this Persona server. |
|  |  | zh-Hans | 这个 Hub 当前使用的是内网地址。在设置可访问此 Hub 的公网地址前，你网络之外的人无法打开分享链接。 | 这台 Persona 服务器当前使用的是内网地址。在设置可访问此 Persona 服务器的公网地址前，你网络之外的人无法打开分享链接。 |
|  |  | ja | このハブは現在プライベートネットワークアドレスを使用しています。このハブに到達できる公開アドレスを設定するまで、外部の人はリンクを開けません。 | この Persona サーバーは現在プライベートネットワークアドレスを使用しています。この Persona サーバーに到達できる公開アドレスを設定するまで、外部の人はリンクを開けません。 |
| `This Hub Is Disconnected` | empty-state title on the Persona server's connection pages: Cloudflare Access, addresses, local proxy, SSH tunnel (CloudflareAccessView.swift:55, HubAddressesView.swift:22, LocalProxyView.swift:17, SSHTunnelView.swift:17) | en | This Hub Is Disconnected | This Persona Server Is Disconnected |
|  |  | zh-Hans | 这台 hub 已经断开 | 这台 Persona 服务器已经断开 |
|  |  | ja | このハブは切断されています | この Persona サーバーは切断されています |
| `This hub is linked to another hub. Open this conversation on that hub to share it. [Agent Sharing]` | conversation sharing guidance / error (Features/AgentSharing/AgentSharingGuidance.swift:114,220) | en | This hub is linked to another hub. Open this conversation on that hub to share it. | This Persona server is linked to another server. Open this conversation on that Persona server to share it. |
|  |  | zh-Hans | 这个 Hub 已关联到另一个 Hub，请到那个 Hub 打开这段对话进行分享。 | 这台 Persona 服务器已关联到另一台服务器，请到那台 Persona 服务器打开这段对话进行分享。 |
|  |  | ja | このハブは別のハブに接続されています。共有するにはそのハブでこの会話を開いてください。 | この Persona サーバーは別のサーバーに接続されています。共有するにはその Persona サーバーでこの会話を開いてください。 |
| `This hub is linked to another hub. Set the sharing address on that hub. [Agent Sharing]` | conversation sharing guidance (Features/AgentSharing/AgentSharingGuidance.swift:137) | en | This hub is linked to another hub. Set the sharing address on that hub. | This Persona server is linked to another server. Set the sharing address on that Persona server. |
|  |  | zh-Hans | 这个 Hub 已关联到另一个 Hub，请在那个 Hub 上设置分享地址。 | 这台 Persona 服务器已关联到另一台服务器，请在那台 Persona 服务器上设置分享地址。 |
|  |  | ja | このハブは別のハブに接続されています。そのハブで共有アドレスを設定してください。 | この Persona サーバーは別のサーバーに接続されています。その Persona サーバーで共有アドレスを設定してください。 |
| `This hub is running an older version that doesn't support sharing this conversation yet. [Agent Sharing]` | conversation sharing guidance, why (Features/AgentSharing/AgentSharingGuidance.swift:45) | en | This hub is running an older version that doesn't support sharing this conversation yet. | This Persona server is running an older version that doesn't support sharing this conversation yet. |
|  |  | zh-Hans | 这个 Hub 运行的是较旧版本，尚不支持分享这段对话。 | 这台 Persona 服务器运行的是较旧版本，尚不支持分享这段对话。 |
|  |  | ja | このハブは古いバージョンのため、この会話の共有にまだ対応していません。 | この Persona サーバーは古いバージョンのため、この会話の共有にまだ対応していません。 |
| `This hub is too old to check or update its version from the app. Update it once with install.sh on the hub machine and it will work.` | Settings › Persona server, update section (Views/Settings/HubUpdateViews.swift:428) | en | This hub is too old to check or update its version from the app. Update it once with install.sh on the hub machine and it will work. | This Persona server is too old to check or update its version from the app. Update it once with install.sh on the computer running the Persona server and it will work. |
|  |  | zh-Hans | 这个 hub 的版本太旧，不支持在 App 里查看和更新版本。在 hub 所在的机器上用 install.sh 更新一次以后就可以了。 | 这台 Persona 服务器的版本太旧，不支持在 App 里查看和更新版本。在运行 Persona 服务器的电脑上用 install.sh 更新一次以后就可以了。 |
|  |  | ja | このハブはバージョンが古いため、アプリからバージョンの確認や更新ができません。ハブのマシンでinstall.shを使って一度更新すると使えるようになります。 | この Persona サーバーはバージョンが古いため、アプリからバージョンの確認や更新ができません。Persona サーバーを動かしているコンピューターでinstall.shを使って一度更新すると使えるようになります。 |
| `This hub needs an update before assistant conversations can be shared. Update Persona on the hub, then try again. [Agent Sharing]` | conversation sharing guidance / error (Features/AgentSharing/AgentSharingGuidance.swift:112,202) | en | This hub needs an update before assistant conversations can be shared. Update Persona on the hub, then try again. | This Persona server needs an update before assistant conversations can be shared. Update the Persona server, then try again. |
|  |  | zh-Hans | 当前 hub 需要更新后才能分享助手对话。请先更新 hub 上的 Persona，然后再试。 | 当前 Persona 服务器需要更新后才能分享助手对话。请先更新 Persona 服务器，然后再试。 |
|  |  | ja | アシスタント会話を共有するにはハブの更新が必要です。ハブの Persona を更新してから、もう一度お試しください。 | アシスタント会話を共有するには Persona サーバーの更新が必要です。Persona サーバーを更新してから、もう一度お試しください。 |
| `This hub only shares hidden page flags. Reordering requires a newer hub.` | Settings › sidebar pages, notice (Features/NavigationSchedules/SidebarPagesSettingsView.swift:158) | en | This hub only shares hidden page flags. Reordering requires a newer hub. | This Persona server only shares hidden page flags. Reordering requires a newer Persona server. |
|  |  | zh-Hans | 当前 Hub 仅支持同步隐藏标记，排序功能需要更新版本 Hub。 | 当前 Persona 服务器仅支持同步隐藏标记，排序功能需要更新版本的 Persona 服务器。 |
|  |  | ja | このハブは非表示フラグのみ共有します。並び替えには新しいバージョンのハブが必要です。 | この Persona サーバーは非表示フラグのみ共有します。並び替えには新しいバージョンの Persona サーバーが必要です。 |
| `This hub runs %@. Before installing, you'll see what an extension can do, and it installs only after you agree.` | extension market, list footer (Views/Settings/ExtensionMarketViews.swift:66) | en | This hub runs %1$@. Before installing, you'll see what an extension can do, and it installs only after you agree. | This Persona server runs %1$@. Before installing, you'll see what an extension can do, and it installs only after you agree. |
|  |  | zh-Hans | 这台 hub 是 %1$@；装之前会列出扩展能做什么，你同意后才装。 | 这台 Persona 服务器是 %1$@；装之前会列出扩展能做什么，你同意后才装。 |
|  |  | ja | このハブは%1$@です。インストール前に拡張機能ができることが表示され、同意した後にインストールされます。 | この Persona サーバーは%1$@です。インストール前に拡張機能ができることが表示され、同意した後にインストールされます。 |
| `This hub runs without a database, so it can't recall messages.` | Settings › Sent as you, recall error (Views/Settings/SentModel.swift:297) | en | This hub runs without a database, so it can't recall messages. | This Persona server runs without a database, so it can't recall messages. |
|  |  | zh-Hans | 这台 hub 没有数据库，不能撤回消息。 | 这台 Persona 服务器没有数据库，不能撤回消息。 |
|  |  | ja | このハブはデータベースなしで動作しているため、メッセージを取り消せません。 | この Persona サーバーはデータベースなしで動作しているため、メッセージを取り消せません。 |
| `This hub runs without a database, so what was sent as you isn't recorded.` | Settings › Sent as you, notice (Views/Settings/SentModel.swift:271) | en | This hub runs without a database, so what was sent as you isn't recorded. | This Persona server runs without a database, so what was sent as you isn't recorded. |
|  |  | zh-Hans | 这台 hub 没有数据库，所以不记录以你的名义发出的内容。 | 这台 Persona 服务器没有数据库，所以不记录以你的名义发出的内容。 |
|  |  | ja | このハブにはデータベースがないため、あなたの名前で送信した内容は記録されません。 | この Persona サーバーにはデータベースがないため、あなたの名前で送信した内容は記録されません。 |
| `This hub version doesn't support the self-check yet. Update the hub to see it here.` | computer detail, self-check section (Views/Machines/NodeHealthSection.swift:225) | en | This hub version doesn't support the self-check yet. Update the hub to see it here. | This Persona server version doesn't support the self-check yet. Update the Persona server to see it here. |
|  |  | zh-Hans | hub 的版本还不支持自检，更新 hub 后可以在这里看 | Persona 服务器的版本还不支持自检，更新 Persona 服务器后可以在这里看 |
|  |  | ja | このハブのバージョンはまだセルフチェックに対応していません。ハブをアップデートするとここで確認できます | この Persona サーバーのバージョンはまだセルフチェックに対応していません。Persona サーバーをアップデートするとここで確認できます |
| `This hub version is too old to upload files. Update the hub and try again.` | terminal file upload error (Views/Session/Terminal/TerminalFiles.swift:19) | en | This hub version is too old to upload files. Update the hub and try again. | This Persona server version is too old to upload files. Update the Persona server and try again. |
|  |  | zh-Hans | hub 版本太旧，还不能上传文件：更新 hub 后再试 | Persona 服务器版本太旧，还不能上传文件：更新 Persona 服务器后再试 |
|  |  | ja | ハブのバージョンが古いため、まだファイルをアップロードできません。ハブをアップデートしてからもう一度お試しください | Persona サーバーのバージョンが古いため、まだファイルをアップロードできません。Persona サーバーをアップデートしてからもう一度お試しください |
| `This hub's selection has settings this version of the app doesn't know. Update the app to change it here; nothing was changed.` | Settings › Knowledge selection (Views/Settings/KnowledgeSelectionView.swift:122) | en | This hub's selection has settings this version of the app doesn't know. Update the app to change it here; nothing was changed. | This Persona server's selection has settings this version of the app doesn't know. Update the app to change it here; nothing was changed. |
|  |  | zh-Hans | 这个 hub 的选择设置里有当前版本 App 不认识的内容。更新 App 后才能在这里修改，现在没有改动任何设置。 | 这台 Persona 服务器的选择设置里有当前版本 App 不认识的内容。更新 App 后才能在这里修改，现在没有改动任何设置。 |
|  |  | ja | このハブの選択には、このバージョンのアプリが認識できない設定が含まれています。ここで変更するにはアプリを更新してください。何も変更していません。 | この Persona サーバーの選択には、このバージョンのアプリが認識できない設定が含まれています。ここで変更するにはアプリを更新してください。何も変更していません。 |
| `This hub's version can't hide it yet. Update the hub and try again` | Settings › Assistants, hide error (Views/Settings/ManagersModel.swift:399) | en | This hub's version can't hide it yet. Update the hub and try again | This Persona server's version can't hide it yet. Update the Persona server and try again |
|  |  | zh-Hans | 这台 hub 的版本还不能隐藏它，升级 hub 后再试 | 这台 Persona 服务器的版本还不能隐藏它，升级 Persona 服务器后再试 |
|  |  | ja | このハブのバージョンではまだ非表示にできません。ハブをアップデートしてからもう一度お試しください | この Persona サーバーのバージョンではまだ非表示にできません。Persona サーバーをアップデートしてからもう一度お試しください |
| `This hub's version can't recall messages. Update the hub and try again.` | Settings › Sent as you, recall error (Views/Settings/SentModel.swift:289) | en | This hub's version can't recall messages. Update the hub and try again. | This Persona server's version can't recall messages. Update the Persona server and try again. |
|  |  | zh-Hans | 这台 hub 的版本还不能撤回消息。请升级 hub 后再试。 | 这台 Persona 服务器的版本还不能撤回消息。请升级 Persona 服务器后再试。 |
|  |  | ja | このハブのバージョンはメッセージの取り消しに対応していません。ハブを更新してから再試行してください。 | この Persona サーバーのバージョンはメッセージの取り消しに対応していません。Persona サーバーを更新してから再試行してください。 |
| `This hub's version doesn't record what was sent as you yet. Update the hub and come back.` | Settings › Sent as you, unsupported (Views/Settings/SentModel.swift:277) | en | This hub's version doesn't record what was sent as you yet. Update the hub and come back. | This Persona server's version doesn't record what was sent as you yet. Update the Persona server and come back. |
|  |  | zh-Hans | 这台 hub 的版本还不记录以你的名义发出的内容。升级 hub 后再来。 | 这台 Persona 服务器的版本还不记录以你的名义发出的内容。升级 Persona 服务器后再来。 |
|  |  | ja | このハブのバージョンは、あなたの名前で送信した内容をまだ記録しません。ハブを更新してからもう一度開いてください。 | この Persona サーバーのバージョンは、あなたの名前で送信した内容をまだ記録しません。Persona サーバーを更新してからもう一度開いてください。 |
| `This hub's version doesn't support several assistants yet. Update the hub and come back.` | Settings › Assistants, unsupported (Views/Settings/ManagersView.swift:27,143) | en | This hub's version doesn't support several assistants yet. Update the hub and come back. | This Persona server's version doesn't support several assistants yet. Update the Persona server and come back. |
|  |  | zh-Hans | 这台 hub 的版本还不支持多个助手，升级 hub 后再来。 | 这台 Persona 服务器的版本还不支持多个助手，升级 Persona 服务器后再来。 |
|  |  | ja | このハブのバージョンはまだ複数のアシスタントに対応していません。ハブをアップデートしてからもう一度開いてください。 | この Persona サーバーのバージョンはまだ複数のアシスタントに対応していません。Persona サーバーをアップデートしてからもう一度開いてください。 |
| `This iPhone can't transcribe %@ on the device either, so no lines show until the hub transcribes again.` | meeting live transcript fallback (Recording/MeetingTranscriptionViews.swift:134) | en | This iPhone can't transcribe %1$@ on the device either, so no lines show until the hub transcribes again. | This iPhone can't transcribe %1$@ on the device either, so no lines show until the Persona server transcribes again. |
|  |  | zh-Hans | 这台 iPhone 也没法在本机转写%1$@，hub 恢复转写之前，这里不会有文字。 | 这台 iPhone 也没法在本机转写%1$@，Persona 服务器恢复转写之前，这里不会有文字。 |
|  |  | ja | この iPhone でも%1$@を端末上で文字起こしできないため、ハブが文字起こしを再開するまで文字は表示されません。 | この iPhone でも%1$@を端末上で文字起こしできないため、Persona サーバーが文字起こしを再開するまで文字は表示されません。 |
| `This iPhone needs iOS 26 or later to transcribe on the device, so no lines show until the hub transcribes again.` | meeting live transcript fallback (Recording/MeetingTranscriptionViews.swift:137) | en | This iPhone needs iOS 26 or later to transcribe on the device, so no lines show until the hub transcribes again. | This iPhone needs iOS 26 or later to transcribe on the device, so no lines show until the Persona server transcribes again. |
|  |  | zh-Hans | 这台 iPhone 需要 iOS 26 或更高版本才能在本机转写，hub 恢复转写之前，这里不会有文字。 | 这台 iPhone 需要 iOS 26 或更高版本才能在本机转写，Persona 服务器恢复转写之前，这里不会有文字。 |
|  |  | ja | この iPhone で端末上の文字起こしをするには iOS 26 以降が必要なため、ハブが文字起こしを再開するまで文字は表示されません。 | この iPhone で端末上の文字起こしをするには iOS 26 以降が必要なため、Persona サーバーが文字起こしを再開するまで文字は表示されません。 |
| `This iPhone · the hub can't transcribe now` | meetings home, transcription line, one line (Recording/MeetingHome.swift:235) | en | This iPhone · the hub can't transcribe now | This iPhone · the Persona server can't transcribe now |
|  |  | zh-Hans | 本机 iPhone · 云端现在用不了 | 本机 iPhone · Persona 服务器现在用不了 |
|  |  | ja | この iPhone · 今はハブで文字起こしできません | この iPhone · 今は Persona サーバーで文字起こしできません |
| `This iPhone's calendar events appear in the to-dos calendar, read on this iPhone only: nothing goes to the hub, and nothing is written back to Calendar. iOS asks for calendar access when you turn this on. [Phone Events]` | Settings › To-dos, phone calendar events footer (Views/Settings/SettingsView.swift:897) | en | This iPhone's calendar events appear in the to-dos calendar, read on this iPhone only: nothing goes to the hub, and nothing is written back to Calendar. iOS asks for calendar access when you turn this on. | This iPhone's calendar events appear in the to-dos calendar, read on this iPhone only: nothing goes to the Persona server, and nothing is written back to Calendar. iOS asks for calendar access when you turn this on. |
|  |  | zh-Hans | 这台 iPhone 日历里的日程会显示在待办日历里，只在这台 iPhone 上读取：不发给 hub，也不写回日历。打开时 iOS 会请求日历权限。 | 这台 iPhone 日历里的日程会显示在待办日历里，只在这台 iPhone 上读取：不发给 Persona 服务器，也不写回日历。打开时 iOS 会请求日历权限。 |
|  |  | ja | このiPhoneのカレンダーの予定をToDoカレンダーに表示します。読み取りはこのiPhoneだけで行い、ハブには送らず、カレンダーにも書き戻しません。オンにするとiOSがカレンダーへのアクセスを求めます。 | このiPhoneのカレンダーの予定をToDoカレンダーに表示します。読み取りはこのiPhoneだけで行い、Persona サーバーには送らず、カレンダーにも書き戻しません。オンにするとiOSがカレンダーへのアクセスを求めます。 |
| `This is demo mode: your message didn't actually reach a computer, and the agents here are sample data. Once you connect your own hub, Persona carries on on that computer.` | demo mode, sample agent reply (App/DemoHub.swift:57) | en | This is demo mode: your message didn't actually reach a computer, and the agents here are sample data. Once you connect your own hub, Persona carries on on that computer. | This is demo mode: your message didn't actually reach a computer, and the agents here are sample data. Once you connect your own Persona server, Persona carries on on that computer. |
|  |  | zh-Hans | 这是体验模式：消息没有真的发到电脑上，这里的 Agent 也只是演示数据。连接你自己的 hub 之后，Persona 会在那台电脑上接着做。 | 这是体验模式：消息没有真的发到电脑上，这里的 Agent 也只是演示数据。连接你自己的 Persona 服务器之后，Persona 会在那台电脑上接着做。 |
|  |  | ja | これはデモモードです。メッセージは実際にはコンピューターに送信されておらず、ここのエージェントもデモ用のデータです。自分のハブに接続すると、Personaがそのコンピューターで作業を続けます。 | これはデモモードです。メッセージは実際にはコンピューターに送信されておらず、ここのエージェントもデモ用のデータです。自分の Persona サーバーに接続すると、Personaがそのコンピューターで作業を続けます。 |
| `This Mac connects to the hub with its own pairing credentials and can't be signed out here.` | "signed in on your Mac" sheet over the Agents list (Views/Settings/DesktopPresence.swift:80) | en | This Mac connects to the hub with its own pairing credentials and can't be signed out here. | This Mac connects to the Persona server with its own pairing credentials and can't be signed out here. |
|  |  | zh-Hans | 这台 Mac 直接用配对凭据连着 hub，不能单独退出。 | 这台 Mac 直接用配对凭据连着 Persona 服务器，不能单独退出。 |
|  |  | ja | このMacはペアリングの認証情報で直接ハブに接続しているため、ここではログアウトできません。 | このMacはペアリングの認証情報で直接 Persona サーバーに接続しているため、ここではログアウトできません。 |
| `This meeting was ended from another device or by the hub.` | meeting ended toast (Recording/MeetingHubStop.swift:64) | en | This meeting was ended from another device or by the hub. | This meeting was ended from another device or by the Persona server. |
|  |  | zh-Hans | 这场会议已在其他设备上或由 hub 结束。 | 这场会议已在其他设备上或由 Persona 服务器结束。 |
|  |  | ja | この会議は別のデバイスまたはハブで終了しました。 | この会議は別のデバイスまたは Persona サーバーで終了しました。 |
| `This meeting's audio also went through your hub to its speech service; the hub deletes that audio once the minutes are written. Audio on this device is %@. Its text in Knowledge is %@.` | recording page footer for a meeting whose audio went to the server (Recording/MeetingTranscriptionViews.swift:202) | en | This meeting's audio also went through your hub to its speech service; the hub deletes that audio once the minutes are written. Audio on this device is %1$@. Its text in Knowledge is %2$@. | This meeting's audio also went through your Persona server to its speech service; the Persona server deletes that audio once the minutes are written. Audio on this device is %1$@. Its text in Knowledge is %2$@. |
|  |  | zh-Hans | 这场会议的音频也经你的 hub 发送到了它的语音服务；会议纪要写好后，hub 会删除那段音频。本机的音频会%1$@。知识库中的文字会%2$@。 | 这场会议的音频也经你的 Persona 服务器发送到了它的语音服务；会议纪要写好后，Persona 服务器会删除那段音频。本机的音频会%1$@。知识库中的文字会%2$@。 |
|  |  | ja | この会議の音声はハブを経由して音声サービスにも送られました。議事録ができるとハブはその音声を削除します。このデバイスの音声は%1$@されます。ナレッジのテキストは%2$@されます。 | この会議の音声は Persona サーバーを経由して音声サービスにも送られました。議事録ができると Persona サーバーはその音声を削除します。このデバイスの音声は%1$@されます。ナレッジのテキストは%2$@されます。 |
| `This meeting's audio, Talk included, goes through your hub to %@, and the hub deletes it once the minutes are written.` | meeting page privacy line beside Talk (Recording/MeetingTranscriptionViews.swift:41) | en | This meeting's audio, Talk included, goes through your hub to %1$@, and the hub deletes it once the minutes are written. | This meeting's audio, Talk included, goes through your Persona server to %1$@, and the Persona server deletes it once the minutes are written. |
|  |  | zh-Hans | 这场会议的音频（包括“说话”）会经你的 hub 发送到 %1$@，会议纪要写好后 hub 就删除它。 | 这场会议的音频（包括“说话”）会经你的 Persona 服务器发送到 %1$@，会议纪要写好后 Persona 服务器就删除它。 |
|  |  | ja | この会議の音声は（「話す」を含め）ハブを経由して %1$@ に送られ、議事録ができるとハブが削除します。 | この会議の音声は（「話す」を含め）Persona サーバーを経由して %1$@ に送られ、議事録ができると Persona サーバーが削除します。 |
| `This meeting's audio, Talk included, goes through your hub to %@. The hub deletes the audio once the minutes are written; the text in Knowledge is %@.` | privacy line under Record (Recording/MeetingTranscriptionViews.swift:24) | en | This meeting's audio, Talk included, goes through your hub to %1$@. The hub deletes the audio once the minutes are written; the text in Knowledge is %2$@. | This meeting's audio, Talk included, goes through your Persona server to %1$@. The Persona server deletes the audio once the minutes are written; the text in Knowledge is %2$@. |
|  |  | zh-Hans | 这场会议的音频（包括“说话”）会经你的 hub 发送到 %1$@。会议纪要写好后，hub 会删除这段音频；知识库中的文字会%2$@。 | 这场会议的音频（包括“说话”）会经你的 Persona 服务器发送到 %1$@。会议纪要写好后，Persona 服务器会删除这段音频；知识库中的文字会%2$@。 |
|  |  | ja | この会議の音声は（「話す」を含め）ハブを経由して %1$@ に送られます。議事録ができるとハブは音声を削除します。ナレッジのテキストは%2$@されます。 | この会議の音声は（「話す」を含め）Persona サーバーを経由して %1$@ に送られます。議事録ができると Persona サーバーは音声を削除します。ナレッジのテキストは%2$@されます。 |
| `This meeting's audio, Talk included, goes through your hub to the speech service it is set up with, and the hub deletes it once the minutes are written.` | meeting page privacy line beside Talk (Recording/MeetingTranscriptionViews.swift:43) | en | This meeting's audio, Talk included, goes through your hub to the speech service it is set up with, and the hub deletes it once the minutes are written. | This meeting's audio, Talk included, goes through your Persona server to the speech service it is set up with, and the Persona server deletes it once the minutes are written. |
|  |  | zh-Hans | 这场会议的音频（包括“说话”）会经你的 hub 发送到它配置的语音服务，会议纪要写好后 hub 就删除它。 | 这场会议的音频（包括“说话”）会经你的 Persona 服务器发送到它配置的语音服务，会议纪要写好后 Persona 服务器就删除它。 |
|  |  | ja | この会議の音声は（「話す」を含め）ハブを経由して、ハブに設定された音声サービスに送られ、議事録ができるとハブが削除します。 | この会議の音声は（「話す」を含め）Persona サーバーを経由して、Persona サーバーに設定された音声サービスに送られ、議事録ができると Persona サーバーが削除します。 |
| `This meeting's audio, Talk included, goes through your hub to the speech service it is set up with. The hub deletes the audio once the minutes are written; the text in Knowledge is %@.` | privacy line under Record (Recording/MeetingTranscriptionViews.swift:26) | en | This meeting's audio, Talk included, goes through your hub to the speech service it is set up with. The hub deletes the audio once the minutes are written; the text in Knowledge is %@. | This meeting's audio, Talk included, goes through your Persona server to the speech service it is set up with. The Persona server deletes the audio once the minutes are written; the text in Knowledge is %@. |
|  |  | zh-Hans | 这场会议的音频（包括“说话”）会经你的 hub 发送到它配置的语音服务。会议纪要写好后，hub 会删除这段音频；知识库中的文字会%@。 | 这场会议的音频（包括“说话”）会经你的 Persona 服务器发送到它配置的语音服务。会议纪要写好后，Persona 服务器会删除这段音频；知识库中的文字会%@。 |
|  |  | ja | この会議の音声は（「話す」を含め）ハブを経由して、ハブに設定された音声サービスに送られます。議事録ができるとハブは音声を削除します。ナレッジのテキストは%@されます。 | この会議の音声は（「話す」を含め）Persona サーバーを経由して、Persona サーバーに設定された音声サービスに送られます。議事録ができると Persona サーバーは音声を削除します。ナレッジのテキストは%@されます。 |
| `This module is turned off on the hub. [Integrations]` | integration detail (Features/Integrations/IntegrationDetailView.swift:231) | en | This module is turned off on the hub. | This module is turned off on the Persona server. |
|  |  | zh-Hans | 该模块在 Hub 上处于关闭状态。 | 该模块在 Persona 服务器上处于关闭状态。 |
|  |  | ja | このモジュールはハブでオフになっています。 | このモジュールは Persona サーバーでオフになっています。 |
| `This proxy isn't on this device: Persona's traffic to the hub, this device's credential and the proxy's password would cross the network unencrypted.` | Settings › Persona server › local proxy, warning (Views/Settings/LocalProxyView.swift:76) | en | This proxy isn't on this device: Persona's traffic to the hub, this device's credential and the proxy's password would cross the network unencrypted. | This proxy isn't on this device: Persona's traffic to the Persona server, this device's credential and the proxy's password would cross the network unencrypted. |
|  |  | zh-Hans | 这个代理不在本机上：Persona 连 hub 的流量、这台设备的凭据和代理密码都会以明文经过网络。 | 这个代理不在本机上：Persona 连 Persona 服务器的流量、这台设备的凭据和代理密码都会以明文经过网络。 |
|  |  | ja | このプロキシはこのデバイス上にありません。Personaからハブへの通信、このデバイスの認証情報、プロキシのパスワードが暗号化されずにネットワークを流れます。 | このプロキシはこのデバイス上にありません。Personaから Persona サーバーへの通信、このデバイスの認証情報、プロキシのパスワードが暗号化されずにネットワークを流れます。 |
| `This record is no longer on the hub.` | Settings › Sent as you, recall error (Views/Settings/SentModel.swift:292) | en | This record is no longer on the hub. | This record is no longer on the Persona server. |
|  |  | zh-Hans | hub 上已没有这条记录。 | Persona 服务器上已没有这条记录。 |
|  |  | ja | この記録はハブにもうありません。 | この記録は Persona サーバーにもうありません。 |
| `This use no longer exists, or the hub doesn't support unified model configuration yet. Refresh the list of uses or update the server.` | Settings › Models, error (Views/Settings/ModelConfigurationModel.swift:645) | en | This use no longer exists, or the hub doesn't support unified model configuration yet. Refresh the list of uses or update the server. | This use no longer exists, or the Persona server doesn't support unified model configuration yet. Refresh the list of uses or update the Persona server. |
|  |  | zh-Hans | 此用途已不存在，或 hub 尚不支持统一模型配置。请刷新用途列表或更新服务器。 | 此用途已不存在，或 Persona 服务器尚不支持统一模型配置。请刷新用途列表或更新 Persona 服务器。 |
|  |  | ja | この用途はもう存在しないか、ハブが統一モデル設定にまだ対応していません。用途一覧を更新するか、サーバーを更新してください。 | この用途はもう存在しないか、Persona サーバーが統一モデル設定にまだ対応していません。用途一覧を更新するか、Persona サーバーを更新してください。 |
| `This version of the app can't show this step. Update the app and tap Start Over, or scan the code on the hub's web page in Settings › Connectors › %@.` | connector sign-in sheet, step this app can't draw (Packages/PersonaKit/Sources/PersonaKit/ConnectorPrompt.swift:75) | en | This version of the app can't show this step. Update the app and tap Start Over, or scan the code on the hub's web page in Settings › Connectors › %1$@. | This version of the app can't show this step. Update the app and tap Start Over, or scan the code on the Persona server's web page in Settings › Integrations › %1$@. |
|  |  | zh-Hans | 这一步这个版本的 App 显示不了。更新 App 后点「重新开始」再试，或在 hub 的网页版 设置 › 连接器 › %1$@ 里扫码。 | 这一步这个版本的 App 显示不了。更新 App 后点「重新开始」再试，或在 Persona 服务器网页版的「设置 › 集成 › %1$@」里扫码。 |
|  |  | ja | このバージョンのアプリではこのステップを表示できません。アプリをアップデートして「最初からやり直す」をタップするか、ハブのWeb版の設定 › コネクタ › %1$@でコードを読み取ってください。 | このバージョンのアプリではこのステップを表示できません。アプリをアップデートして「最初からやり直す」をタップするか、Persona サーバーのWeb版の「設定 › 連携 › %1$@」でコードを読み取ってください。 |
| `Three forms: https://example.com/extensions/ (an address not ending in .json reads persona-extensions.json under it); github:owner/repo (the one at the repo root; private repos need a token); git:<address>[#branch] (git@host:path.git, ssh://…, https://…; uses the hub machine's own SSH credentials, no token).` | extension market, add-market source help (Views/Settings/ExtensionMarketViews.swift:824) | en | Three forms: https://example.com/extensions/ (an address not ending in .json reads persona-extensions.json under it); github:owner/repo (the one at the repo root; private repos need a token); git:<address>[#branch] (git@host:path.git, ssh://…, https://…; uses the hub machine's own SSH credentials, no token). | Three forms: https://example.com/extensions/ (an address not ending in .json reads persona-extensions.json under it); github:owner/repo (the one at the repo root; private repos need a token); git:<address>[#branch] (git@host:path.git, ssh://…, https://…; uses the SSH credentials of the computer running the Persona server, no token). |
|  |  | zh-Hans | 三种写法：https://example.com/extensions/（不以 .json 结尾的读它下面的 persona-extensions.json）；github:owner/repo（仓库根目录的那份，私有的要 token）；git:<地址>[#分支]（git@host:path.git、ssh://…、https://…，用 hub 机器自己的 SSH 凭据，不用 token）。 | 三种写法：https://example.com/extensions/（不以 .json 结尾的读它下面的 persona-extensions.json）；github:owner/repo（仓库根目录的那份，私有的要 token）；git:<地址>[#分支]（git@host:path.git、ssh://…、https://…，用运行 Persona 服务器的电脑自己的 SSH 凭据，不用 token）。 |
|  |  | ja | 3つの書き方：https://example.com/extensions/（.jsonで終わらない場合はその下のpersona-extensions.jsonを読みます）、github:owner/repo（リポジトリのルートにあるもの。プライベートはトークンが必要）、git:<アドレス>[#ブランチ]（git@host:path.git、ssh://…、https://…。ハブのマシン自身のSSH認証情報を使い、トークンは不要）。 | 3つの書き方：https://example.com/extensions/（.jsonで終わらない場合はその下のpersona-extensions.jsonを読みます）、github:owner/repo（リポジトリのルートにあるもの。プライベートはトークンが必要）、git:<アドレス>[#ブランチ]（git@host:path.git、ssh://…、https://…。Persona サーバーを動かしているコンピューター自身のSSH認証情報を使い、トークンは不要）。 |
| `Transcribed on the hub` | meeting page subtitle / transcription details title (Recording/MeetingPage.swift:982, MeetingTranscriptionViews.swift:171) | en | Transcribed on the hub | Transcribed on the Persona server |
|  |  | zh-Hans | 在 hub 上转写 | 在 Persona 服务器上转写 |
|  |  | ja | ハブで文字起こし | Persona サーバーで文字起こし |
| `Transcribing on this device needs iOS 26 or later. You can transcribe recordings on your hub instead.` | recording transcription availability note (Recording/RecordingSpeech.swift:27) | en | Transcribing on this device needs iOS 26 or later. You can transcribe recordings on your hub instead. | Transcribing on this device needs iOS 26 or later. You can transcribe recordings on your Persona server instead. |
|  |  | zh-Hans | 在本设备上转写需要 iOS 26 或更高版本。你可以改为在 hub 上转写录音。 | 在本设备上转写需要 iOS 26 或更高版本。你可以改为在 Persona 服务器上转写录音。 |
|  |  | ja | このデバイスでの文字起こしにはiOS 26以降が必要です。代わりにハブで録音を文字起こしできます。 | このデバイスでの文字起こしにはiOS 26以降が必要です。代わりに Persona サーバーで録音を文字起こしできます。 |
| `Translation isn't available in demo mode. Connect your own hub and try again.` | demo mode, translation error (App/DemoHub.swift:521) | en | Translation isn't available in demo mode. Connect your own hub and try again. | Translation isn't available in demo mode. Connect your own Persona server and try again. |
|  |  | zh-Hans | 体验模式里不翻译：连接你自己的 hub 后再试 | 体验模式里不翻译：连接你自己的 Persona 服务器后再试 |
|  |  | ja | デモモードでは翻訳できません。自分のハブに接続してからもう一度お試しください。 | デモモードでは翻訳できません。自分の Persona サーバーに接続してからもう一度お試しください。 |
| `Try again once connected to the hub.` | call / voice chat unavailable notice (Calls/OwnerCall.swift:305, Voice/VoiceNotes.swift:79) | en | Try again once connected to the hub. | Try again once connected to the Persona server. |
|  |  | zh-Hans | 连上 hub 后再试一次。 | 连上 Persona 服务器后再试一次。 |
|  |  | ja | ハブに接続してからもう一度お試しください。 | Persona サーバーに接続してからもう一度お試しください。 |
| `Turn on realtime voice in Settings › Extensions. If the hub is too old, update it first.` | voice chat unavailable notice (Voice/VoiceNotes.swift:60) | en | Turn on realtime voice in Settings › Extensions. If the hub is too old, update it first. | Turn on realtime voice in Settings › Integrations & Extensions. If the Persona server is too old, update it first. |
|  |  | zh-Hans | 在设置 › 扩展里打开实时语音；hub 太旧时先更新 hub。 | 在「设置 › 连接与扩展」里打开实时语音；Persona 服务器太旧时先更新它。 |
|  |  | ja | 設定 › 拡張機能でリアルタイム音声をオンにしてください。ハブが古い場合は先にハブを更新してください。 | 「設定 › 連携と拡張機能」でリアルタイム音声をオンにしてください。Persona サーバーが古い場合は先に更新してください。 |
| `Turns on the built-in extension “Phone control” on your hub. You can turn it off again in Settings › Extensions.` | iPhone setup, Phone control details (Views/Settings/IPhoneSetupView.swift:130) | en | Turns on the built-in extension “Phone control” on your hub. You can turn it off again in Settings › Extensions. | Turns on the built-in extension “Phone control” on your Persona server. You can turn it off again in Settings › Integrations & Extensions. |
|  |  | zh-Hans | 打开 hub 上的内置扩展「手机操控」。之后可以在「设置 › 扩展」里再关掉。 | 打开 Persona 服务器上的内置扩展「手机操控」。之后可以在「设置 › 连接与扩展」里再关掉。 |
|  |  | ja | ハブの内蔵機能拡張「iPhone操作」をオンにします。「設定 › 機能拡張」でいつでもオフにできます。 | Persona サーバーの内蔵機能拡張「iPhone操作」をオンにします。「設定 › 連携と拡張機能」でいつでもオフにできます。 |
| `Type the address, connect through an SSH tunnel, or make a code with a command on the hub's machine.` | Settings, connect to a Persona server, ways-to-pair footer (Views/Settings/SettingsView.swift:1240) | en | Type the address, connect through an SSH tunnel, or make a code with a command on the hub's machine. | Type the address, connect through an SSH tunnel, or make a code with a command on the computer running the Persona server. |
|  |  | zh-Hans | 手动输入地址、经 SSH 隧道连接，或者在 hub 所在的机器上用命令出码。 | 手动输入地址、经 SSH 隧道连接，或者在运行 Persona 服务器的电脑上用命令出码。 |
|  |  | ja | アドレスを入力する、SSH トンネル経由で接続する、または hub のマシンでコマンドを使ってコードを出します。 | アドレスを入力する、SSH トンネル経由で接続する、または Persona サーバーを動かしているコンピューターでコマンドを使ってコードを出します。 |
| `Update Hub` | Settings › Persona server, update button, one line (Views/Settings/HubUpdateViews.swift:518) | en | Update Hub | Update Persona Server |
|  |  | zh-Hans | 更新 hub | 更新 Persona 服务器 |
|  |  | ja | ハブを更新 | Persona サーバーを更新 |
| `Update Hub Automatically` | Settings › Persona server, auto-update switch, one line (Views/Settings/HubUpdateViews.swift:674) | en | Update Hub Automatically | Update Persona Server Automatically |
|  |  | zh-Hans | 自动更新 hub | 自动更新 Persona 服务器 |
|  |  | ja | ハブを自動アップデート | Persona サーバーを自動アップデート |
| `Update Persona on the hub machine to see and manage what it's watching for you here.` | Assistant › Watches, unavailable state (Views/Assistant/AssistantWatchesView.swift:39) | en | Update Persona on the hub machine to see and manage what it's watching for you here. | Update the Persona server to see and manage what Persona is watching for you here. |
|  |  | zh-Hans | 更新 hub 机器上的 Persona 后，就能在这里查看和管理它正在帮你盯的事。 | 更新 Persona 服务器后，就能在这里查看和管理 Persona 正在帮你盯的事。 |
|  |  | ja | ハブのマシンのPersonaを更新すると、見守っている内容をここで確認・管理できます。 | Persona サーバーを更新すると、見守っている内容をここで確認・管理できます。 |
| `Update Persona on the hub to the latest version, then check again. [Agent Sharing]` | conversation sharing guidance, next step (Features/AgentSharing/AgentSharingGuidance.swift:46) | en | Update Persona on the hub to the latest version, then check again. | Update the Persona server to the latest version, then check again. |
|  |  | zh-Hans | 请将 Hub 上的 Persona 更新到最新版本，然后重新检查。 | 请将 Persona 服务器更新到最新版本，然后重新检查。 |
|  |  | ja | ハブ上のPersonaを最新バージョンに更新してから、もう一度確認してください。 | Persona サーバーを最新バージョンに更新してから、もう一度確認してください。 |
| `Update Persona on this hub [Agent Sharing]` | conversation sharing guidance, title (Features/AgentSharing/AgentSharingGuidance.swift:44,80) | en | Update Persona on this hub | Update this Persona server |
|  |  | zh-Hans | 更新这个 Hub 上的 Persona | 更新这台 Persona 服务器 |
|  |  | ja | このハブのPersonaをアップデート | この Persona サーバーをアップデート |
| `Update Persona on this hub to manage sharing links here. [Sharing Site]` | Settings › Sharing site, unsupported (Views/Settings/SharingSiteSettingsView.swift:144) | en | Update Persona on this hub to manage sharing links here. | Update this Persona server to manage sharing links here. |
|  |  | zh-Hans | 请更新这个 Hub 上的 Persona，以在此处管理分享链接。 | 请更新这台 Persona 服务器，以在此处管理分享链接。 |
|  |  | ja | ここで共有リンクを管理するには、このハブのPersonaをアップデートしてください。 | ここで共有リンクを管理するには、この Persona サーバーをアップデートしてください。 |
| `Update the hub` | Lark chat history, short problem label (Views/Inbox/Lark/LarkHistoryPaging.swift:19) | en | Update the hub | Update the Persona server |
|  |  | zh-Hans | 请更新 Hub | 请更新 Persona 服务器 |
|  |  | ja | ハブをアップデートしてください | Persona サーバーをアップデートしてください |
| `Update the hub [Home Widgets]` | Home Screen health widget and Apple Watch intake complication (Shared/HomeWidgets/HomeHealthViews.swift:28, Shared/WatchIntakeComplicationView.swift:27) | en | Update the hub | Update the Persona server |
|  |  | zh-Hans | 需要更新 hub | 需要更新 Persona 服务器 |
|  |  | ja | ハブを更新してください | Persona サーバーを更新してください |
| `Update the hub and the Lark gateway first to use the message display settings.` | Lark message display settings, error (Views/Inbox/Lark/LarkMessageDisplay.swift:136) | en | Update the hub and the Lark gateway first to use the message display settings. | Update the Persona server and the Lark gateway first to use the message display settings. |
|  |  | zh-Hans | 请先更新 Hub 和飞书网关，再使用消息显示设置。 | 请先更新 Persona 服务器和飞书网关，再使用消息显示设置。 |
|  |  | ja | メッセージ表示の設定を使うには、先にハブとLarkゲートウェイをアップデートしてください。 | メッセージ表示の設定を使うには、先に Persona サーバーとLarkゲートウェイをアップデートしてください。 |
| `Update the hub before sending attachments.` | Lark chat toast (Views/Inbox/Lark/LarkChatView.swift:1208) | en | Update the hub before sending attachments. | Update the Persona server before sending attachments. |
|  |  | zh-Hans | 请先更新 Hub，再发送附件 | 请先更新 Persona 服务器，再发送附件 |
|  |  | ja | 添付ファイルを送信する前にハブを更新してください。 | 添付ファイルを送信する前に Persona サーバーを更新してください。 |
| `Update the hub to load earlier messages` | Lark chat history, problem (Views/Inbox/Lark/LarkHistoryPaging.swift:19,98) | en | Update the hub to load earlier messages | Update the Persona server to load earlier messages |
|  |  | zh-Hans | 更新 Hub 后可加载更早的消息 | 更新 Persona 服务器后可加载更早的消息 |
|  |  | ja | 以前のメッセージを読み込むにはハブをアップデートしてください | 以前のメッセージを読み込むには Persona サーバーをアップデートしてください |
| `Update the hub to see more details, such as when it was created and who can open it.` | file info sheet (Views/Session/FileInfoSheet.swift:224) | en | Update the hub to see more details, such as when it was created and who can open it. | Update the Persona server to see more details, such as when it was created and who can open it. |
|  |  | zh-Hans | 更新 hub 后能看到更多信息，比如创建时间和谁能打开它。 | 更新 Persona 服务器后能看到更多信息，比如创建时间和谁能打开它。 |
|  |  | ja | hub を更新すると、作成日や開ける人などの詳しい情報が見られます。 | Persona サーバーを更新すると、作成日や開ける人などの詳しい情報が見られます。 |
| `Update the hub to see what's using space on this computer.` | computer storage usage map (Views/Machines/UsageMapModel.swift:45) | en | Update the hub to see what's using space on this computer. | Update the Persona server to see what's using space on this computer. |
|  |  | zh-Hans | 更新 Hub 后才能查看这台电脑的空间占用。 | 更新 Persona 服务器后才能查看这台电脑的空间占用。 |
|  |  | ja | このコンピュータの容量の内訳を見るには Hub をアップデートしてください。 | このコンピューターの容量の内訳を見るには Persona サーバーをアップデートしてください。 |
| `Update the hub to see which way its pushes take.` | push health, what to do (Settings › Notifications; App/PushHealth.swift:184) | en | Update the hub to see which way its pushes take. | Update the Persona server to see which way its pushes take. |
|  |  | zh-Hans | 更新 hub 后能看到推送走哪条路。 | 更新 Persona 服务器后能看到推送走哪条路。 |
|  |  | ja | hub を更新すると、プッシュの経路が表示されます。 | Persona サーバーを更新すると、プッシュの経路が表示されます。 |
| `Update the hub to sync pinned chats · Check Again` | Lark conversations, sync status row (Views/Inbox/Lark/LarkConversationsView.swift:541) | en | Update the hub to sync pinned chats · Check Again | Update the Persona server to sync pinned chats · Check Again |
|  |  | zh-Hans | 更新 Hub 后可同步置顶 · 重新检查 | 更新 Persona 服务器后可同步置顶 · 重新检查 |
|  |  | ja | ハブをアップデートすると固定チャットを同期できます・再確認 | Persona サーバーをアップデートすると固定チャットを同期できます・再確認 |
| `Update the hub to turn this on. Until then, the card stays off.` | Settings › Agent, Changed files switch footer (Views/Settings/SettingsAgentView.swift:127) | en | Update the hub to turn this on. Until then, the card stays off. | Update the Persona server to turn this on. Until then, the card stays off. |
|  |  | zh-Hans | 更新 hub 后才能打开。在此之前不显示这张卡片。 | 更新 Persona 服务器后才能打开。在此之前不显示这张卡片。 |
|  |  | ja | ハブを更新するとオンにできます。それまではカードを表示しません。 | Persona サーバーを更新するとオンにできます。それまではカードを表示しません。 |
| `Update the hub to use encrypted messages. Open the hub in Settings and check for updates, then check again to continue.` | Lark encrypted messages, error (Views/Inbox/Lark/LarkNativeEncryption.swift:51) | en | Update the hub to use encrypted messages. Open the hub in Settings and check for updates, then check again to continue. | Update the Persona server to use encrypted messages. Open Persona server in Settings and check for updates, then check again to continue. |
|  |  | zh-Hans | 升级 Hub 后可使用加密消息。请在设置中打开 Hub，检查更新；升级后重新检查即可继续。 | 升级 Persona 服务器后可使用加密消息。请在设置中打开「Persona 服务器」，检查更新；升级后重新检查即可继续。 |
|  |  | ja | 暗号化メッセージを使うにはハブをアップデートしてください。設定でハブを開いてアップデートを確認し、アップデート後に再確認すると続行できます。 | 暗号化メッセージを使うには Persona サーバーをアップデートしてください。設定で「Persona サーバー」を開いてアップデートを確認し、アップデート後に再確認すると続行できます。 |
| `Update the hub to use pinned messages. Open the hub in Settings and check for updates.` | Lark pinned messages, error (Views/Inbox/Lark/LarkChatPins.swift:39) | en | Update the hub to use pinned messages. Open the hub in Settings and check for updates. | Update the Persona server to use pinned messages. Open Persona server in Settings and check for updates. |
|  |  | zh-Hans | 升级 Hub 后可使用 Pin 消息。请在设置中打开 Hub，检查更新。 | 升级 Persona 服务器后可使用 Pin 消息。请在设置中打开「Persona 服务器」，检查更新。 |
|  |  | ja | ピン留めメッセージを使うにはハブをアップデートしてください。設定でハブを開き、アップデートを確認してください。 | ピン留めメッセージを使うには Persona サーバーをアップデートしてください。設定で「Persona サーバー」を開き、アップデートを確認してください。 |
| `Update the hub to use starred messages with this assistant.` | Assistant › Starred messages, unavailable (Views/Assistant/StarredMessagesPage.swift:39) | en | Update the hub to use starred messages with this assistant. | Update the Persona server to use starred messages with this assistant. |
|  |  | zh-Hans | 更新 Hub 后即可使用此助手的收藏消息。 | 更新 Persona 服务器后即可使用此助手的收藏消息。 |
|  |  | ja | このアシスタントでスター付きメッセージを使うには、ハブを更新してください。 | このアシスタントでスター付きメッセージを使うには、Persona サーバーを更新してください。 |
| `Update the hub to view your in-app notifications list. [Notifications]` | Inbox notification history, unavailable (Views/Inbox/InboxHistoryList.swift:188) | en | Update the hub to view your in-app notifications list. | Update the Persona server to view your in-app notifications list. |
|  |  | zh-Hans | 升级中枢后即可在 App 内查看通知列表。 | 升级 Persona 服务器后即可在 App 内查看通知列表。 |
|  |  | ja | ハブを更新すると、アプリ内で通知一覧を表示できます。 | Persona サーバーを更新すると、アプリ内で通知一覧を表示できます。 |
| `Update the Lark extension on the hub to reply to a message with images and files.` | Lark chat toast (Views/Inbox/Lark/LarkChatView.swift:1404) | en | Update the Lark extension on the hub to reply to a message with images and files. | Update the Lark extension on the Persona server to reply to a message with images and files. |
|  |  | zh-Hans | 需要更新 Hub 上的飞书扩展，才能引用消息发送图片和文件 | 需要更新 Persona 服务器上的飞书扩展，才能引用消息发送图片和文件 |
|  |  | ja | 画像やファイルを引用して送信するには、ハブのLark拡張機能を更新する必要があります。 | 画像やファイルを引用して送信するには、Persona サーバーのLark拡張機能を更新する必要があります。 |
| `Update the Lark extension on the hub to reply with attachments.` | Lark chat composer note (Views/Inbox/Lark/LarkChatView.swift:696) | en | Update the Lark extension on the hub to reply with attachments. | Update the Lark extension on the Persona server to reply with attachments. |
|  |  | zh-Hans | 更新 Hub 上的飞书扩展后才能引用发送附件 | 更新 Persona 服务器上的飞书扩展后才能引用发送附件 |
|  |  | ja | 添付ファイルを引用して送信するには、ハブのLark拡張機能を更新してください。 | 添付ファイルを引用して送信するには、Persona サーバーのLark拡張機能を更新してください。 |
| `Update the Lark extension on the hub to send images and files in topics.` | Lark topic toast (Views/Inbox/Lark/LarkThreadView.swift:354) | en | Update the Lark extension on the hub to send images and files in topics. | Update the Lark extension on the Persona server to send images and files in topics. |
|  |  | zh-Hans | 需要更新 Hub 上的飞书扩展，才能在话题里发送图片和文件 | 需要更新 Persona 服务器上的飞书扩展，才能在话题里发送图片和文件 |
|  |  | ja | トピックで画像やファイルを送信するには、ハブのLark拡張機能をアップデートしてください。 | トピックで画像やファイルを送信するには、Persona サーバーのLark拡張機能をアップデートしてください。 |
| `Update this hub and configure a publishing origin to publish and manage static web pages. [Web Publishing]` | published pages, unavailable (Views/WebPublishing/PublishedPagesView.swift:240) | en | Update this hub and configure a publishing origin to publish and manage static web pages. | Update this Persona server and configure a publishing origin to publish and manage static web pages. |
|  |  | zh-Hans | 请升级中心并配置独立发布域名，即可发布和管理静态网页。 | 请升级这台 Persona 服务器并配置独立发布域名，即可发布和管理静态网页。 |
|  |  | ja | 静的Webページを公開・管理するには、ハブを更新して公開オリジンを設定してください。 | 静的Webページを公開・管理するには、Persona サーバーを更新して公開オリジンを設定してください。 |
| `Update your hub first` | Health today section (Modules/Health/HealthTodaySection.swift:22) | en | Update your hub first | Update your Persona server first |
|  |  | zh-Hans | 先更新 hub | 先更新 Persona 服务器 |
|  |  | ja | 先にhubを更新してください | 先に Persona サーバーを更新してください |
| `Updates wait until the assistant and all agents are idle before restarting the hub; if the new version doesn't start, it rolls back automatically. Connections drop briefly during the restart.` | Settings › Persona server, update footer (Views/Settings/HubUpdateViews.swift:537) | en | Updates wait until the assistant and all agents are idle before restarting the hub; if the new version doesn't start, it rolls back automatically. Connections drop briefly during the restart. | Updates wait until the assistant and all agents are idle before restarting the Persona server; if the new version doesn't start, it rolls back automatically. Connections drop briefly during the restart. |
|  |  | zh-Hans | 更新会等助手和所有 Agent 都空闲时再重启 hub；新版本起不来会自动回到上一版。重启期间连接会断开一会儿。 | 更新会等助手和所有 Agent 都空闲时再重启 Persona 服务器；新版本起不来会自动回到上一版。重启期间连接会断开一会儿。 |
|  |  | ja | アップデートは、アシスタントとすべてのエージェントがアイドルになってからハブを再起動します。新しいバージョンが起動しない場合は自動で前のバージョンに戻ります。再起動中は接続が一時的に切れます。 | アップデートは、アシスタントとすべてのエージェントがアイドルになってから Persona サーバーを再起動します。新しいバージョンが起動しない場合は自動で前のバージョンに戻ります。再起動中は接続が一時的に切れます。 |
| `Use a separate address only if you want shared pages on a different domain from your hub. [Sharing Site]` | Settings › Sharing site, address footer (Views/Settings/SharingSiteSettingsView.swift:385) | en | Use a separate address only if you want shared pages on a different domain from your hub. | Use a separate address only if you want shared pages on a different domain from your Persona server. |
|  |  | zh-Hans | 仅当你希望分享页面使用与 Hub 不同的域名时，才需要填写独立地址。 | 仅当你希望分享页面使用与 Persona 服务器不同的域名时，才需要填写独立地址。 |
|  |  | ja | 共有ページをハブとは別のドメインで公開したい場合のみ、専用のアドレスを設定してください。 | 共有ページを Persona サーバーとは別のドメインで公開したい場合のみ、専用のアドレスを設定してください。 |
| `Use hub address [Sharing Site]` | Settings › Sharing site, button, one line (Views/Settings/SharingSiteSettingsView.swift:365) | en | Use hub address | Use Persona server address |
|  |  | zh-Hans | 使用 Hub 地址 | 使用 Persona 服务器地址 |
|  |  | ja | ハブのアドレスを使用 | Persona サーバーのアドレスを使用 |
| `Used the package cached on the hub` | extension operation step detail (Views/Settings/ExtensionOperations.swift:363) | en | Used the package cached on the hub | Used the package cached on the Persona server |
|  |  | zh-Hans | 用了 hub 上缓存的包 | 用了 Persona 服务器上缓存的包 |
|  |  | ja | hubにキャッシュされたパッケージを使用 | Persona サーバーにキャッシュされたパッケージを使用 |
| `Using your hub's address by default. [Sharing Site]` | Settings › Sharing site, address footer (Views/Settings/SharingSiteSettingsView.swift:402) | en | Using your hub's address by default. | Using your Persona server's address by default. |
|  |  | zh-Hans | 默认使用你的 Hub 地址。 | 默认使用你的 Persona 服务器地址。 |
|  |  | ja | デフォルトでハブのアドレスを使用しています。 | デフォルトで Persona サーバーのアドレスを使用しています。 |
| `Via hub` | screen sharing, connection route label (Modules/ScreenShare/ScreenVideoUI.swift:83) | en | Via hub | Via Persona server |
|  |  | zh-Hans | 经 hub 中转 | 经 Persona 服务器中转 |
|  |  | ja | ハブ経由 | Persona サーバー経由 |
| `Voice chats with Persona aren't available in the car right now. They're turned off on the hub machine or not part of this app.` | CarPlay screen when voice is unavailable (App/CarVoice.swift:57) | en | Voice chats with Persona aren't available in the car right now. They're turned off on the hub machine or not part of this app. | Voice chats with Persona aren't available in the car right now. They're turned off on the computer running the Persona server or not part of this app. |
|  |  | zh-Hans | 现在无法在车上和 Persona 语音聊天：hub 所在的机器上已关闭，或这个 App 不包含此功能。 | 现在无法在车上和 Persona 语音聊天：运行 Persona 服务器的电脑上已关闭，或这个 App 不包含此功能。 |
|  |  | ja | 車内での Persona との音声チャットは現在ご利用いただけません。ハブのマシンでオフになっているか、このアプリに含まれていません。 | 車内での Persona との音声チャットは現在ご利用いただけません。Persona サーバーを動かしているコンピューターでオフになっているか、このアプリに含まれていません。 |
| `Waiting for hub…` | Live Activity on the Lock Screen when stale, one line (PersonaWidgets/FleetLiveActivity.swift:375) | en | Waiting for hub… | Waiting for the Persona server… |
|  |  | zh-Hans | 等待 hub 更新… | 等待 Persona 服务器更新… |
|  |  | ja | ハブの更新を待っています… | Persona サーバーの更新を待っています… |
| `Waiting for the hub` | meeting page / recording wrap-up status (Recording/MeetingPage.swift:933, RecordingWrapUp.swift:166,214) | en | Waiting for the hub | Waiting for the Persona server |
|  |  | zh-Hans | 等待 hub | 等待 Persona 服务器 |
|  |  | ja | ハブを待っています | Persona サーバーを待っています |
| `Waiting for the hub to send the program` | Settings › Extensions, program status (Views/Settings/ExtensionsModel.swift:115) | en | Waiting for the hub to send the program | Waiting for the Persona server to send the program |
|  |  | zh-Hans | 等 hub 把程序发过去 | 等 Persona 服务器把程序发过去 |
|  |  | ja | ハブからプログラムが送られるのを待っています | Persona サーバーからプログラムが送られるのを待っています |
| `Waiting for Wi-Fi to send the audio to the hub.` | meeting transcription fallback line (Recording/MeetingTranscriptionViews.swift:65) | en | Waiting for Wi-Fi to send the audio to the hub. | Waiting for Wi-Fi to send the audio to the Persona server. |
|  |  | zh-Hans | 等连上 Wi-Fi 再把音频发给 hub。 | 等连上 Wi-Fi 再把音频发给 Persona 服务器。 |
|  |  | ja | Wi-Fi につながったら音声をハブに送ります。 | Wi-Fi につながったら音声を Persona サーバーに送ります。 |
| `Waiting for Wi-Fi to send the audio to the hub. Showing this iPhone's transcript.` | meeting transcription fallback line (Recording/MeetingTranscriptionViews.swift:66) | en | Waiting for Wi-Fi to send the audio to the hub. Showing this iPhone's transcript. | Waiting for Wi-Fi to send the audio to the Persona server. Showing this iPhone's transcript. |
|  |  | zh-Hans | 等连上 Wi-Fi 再把音频发给 hub。先显示这台 iPhone 的转写。 | 等连上 Wi-Fi 再把音频发给 Persona 服务器。先显示这台 iPhone 的转写。 |
|  |  | ja | Wi-Fi につながったら音声をハブに送ります。今はこの iPhone の文字起こしを表示しています。 | Wi-Fi につながったら音声を Persona サーバーに送ります。今はこの iPhone の文字起こしを表示しています。 |
| `Waiting messages weren't sent: their chat wasn't found on the hub.` | outbox failure reason on a chat (App/Outbox.swift:58) | en | Waiting messages weren't sent: their chat wasn't found on the hub. | Waiting messages weren't sent: their chat wasn't found on the Persona server. |
|  |  | zh-Hans | 等待发送的消息没有发出：在 hub 上找不到它们所在的对话。 | 等待发送的消息没有发出：在 Persona 服务器上找不到它们所在的对话。 |
|  |  | ja | 送信待ちのメッセージは送信されませんでした。送信先のチャットがハブで見つかりません。 | 送信待ちのメッセージは送信されませんでした。送信先のチャットが Persona サーバーで見つかりません。 |
| `Web development updates need a Linux or macOS hub that starts the built-in assistant.` | Settings › Persona server, update source picker (Views/Settings/HubUpdateViews.swift:251) | en | Web development updates need a Linux or macOS hub that starts the built-in assistant. | Web development updates need a Persona server on Linux or macOS that starts the built-in assistant. |
|  |  | zh-Hans | Web 开发版更新需要运行内置助手的 Linux 或 macOS 服务端。 | Web 开发版更新需要一台在 Linux 或 macOS 上运行、会启动内置助手的 Persona 服务器。 |
|  |  | ja | Web開発版の更新には、内蔵アシスタントを起動する Linux または macOS のハブが必要です。 | Web開発版の更新には、内蔵アシスタントを起動する Linux または macOS の Persona サーバーが必要です。 |
| `Web publishing is currently paused by the hub admin, so confirmation is required. [Web Publishing]` | web publishing confirm card (Views/WebPublishing/WebPublishingText.swift:174) | en | Web publishing is currently paused by the hub admin, so confirmation is required. | Web publishing is currently paused by the Persona server's admin, so confirmation is required. |
|  |  | zh-Hans | 中心管理员已暂停全部网页发布，需要你再次确认。 | Persona 服务器管理员已暂停全部网页发布，需要你再次确认。 |
|  |  | ja | ハブ管理者によりWeb公開が一時停止されているため確認が必要です。 | Persona サーバーの管理者によりWeb公開が一時停止されているため確認が必要です。 |
| `Web publishing is currently paused by the hub admin. Public links return 404 until resumed. [Web Publishing]` | published pages banner (Views/WebPublishing/PublishedPagesView.swift:293) | en | Web publishing is currently paused by the hub admin. Public links return 404 until resumed. | Web publishing is currently paused by the Persona server's admin. Public links return 404 until resumed. |
|  |  | zh-Hans | 中心管理员已暂停全部网页发布，恢复前所有公开链接均返回 404。 | Persona 服务器管理员已暂停全部网页发布，恢复前所有公开链接均返回 404。 |
|  |  | ja | ハブ管理者によりWeb公開が一時停止されています。再開されるまで公開リンクはすべて404を返します。 | Persona サーバーの管理者によりWeb公開が一時停止されています。再開されるまで公開リンクはすべて404を返します。 |
| `Web publishing is not configured on this hub. [Web Publishing]` | web publishing confirm card (Views/WebPublishing/WebPublishConfirmCard.swift:363) | en | Web publishing is not configured on this hub. | Web publishing is not configured on this Persona server. |
|  |  | zh-Hans | 此中心尚未启用网页发布。 | 此 Persona 服务器尚未启用网页发布。 |
|  |  | ja | このハブではWeb公開が設定されていません。 | この Persona サーバーではWeb公開が設定されていません。 |
| `When an extension from these markets has a new version, the hub installs it while the extension is idle, and asks you first if it wants more permissions. You can turn this off for each extension on its own page.` | extension market, auto-update footer (Views/Settings/ExtensionMarketViews.swift:632) | en | When an extension from these markets has a new version, the hub installs it while the extension is idle, and asks you first if it wants more permissions. You can turn this off for each extension on its own page. | When an extension from these markets has a new version, the Persona server installs it while the extension is idle, and asks you first if it wants more permissions. You can turn this off for each extension on its own page. |
|  |  | zh-Hans | 从这些市场装的扩展出了新版本，扩展空闲时 hub 自动装上；要的权限变多时先问你。每个扩展也可以在自己的页面里单独关掉。 | 从这些市场装的扩展出了新版本，扩展空闲时 Persona 服务器自动装上；要的权限变多时先问你。每个扩展也可以在自己的页面里单独关掉。 |
|  |  | ja | これらのマーケットからの拡張機能に新しいバージョンが出ると、拡張機能がアイドルのときにハブが自動でインストールします。必要な権限が増える場合は先に確認します。拡張機能ごとにそのページでオフにすることもできます。 | これらのマーケットからの拡張機能に新しいバージョンが出ると、拡張機能がアイドルのときに Persona サーバーが自動でインストールします。必要な権限が増える場合は先に確認します。拡張機能ごとにそのページでオフにすることもできます。 |
| `When off, the app connects to the hub directly first and only uses the proxy if that fails, then checks every 2 minutes whether the direct connection works again. Only Persona's traffic to the hub goes through the proxy.` | Settings › Persona server › local proxy, switch footer (Views/Settings/LocalProxyView.swift:108) | en | When off, the app connects to the hub directly first and only uses the proxy if that fails, then checks every 2 minutes whether the direct connection works again. Only Persona's traffic to the hub goes through the proxy. | When off, the app connects to the Persona server directly first and only uses the proxy if that fails, then checks every 2 minutes whether the direct connection works again. Only Persona's traffic to the Persona server goes through the proxy. |
|  |  | zh-Hans | 关闭时先直连 hub，连不上才走代理，之后每 2 分钟检查一次直连是否恢复。只有 Persona 连 hub 的流量经过代理。 | 关闭时先直连 Persona 服务器，连不上才走代理，之后每 2 分钟检查一次直连是否恢复。只有 Persona 连 Persona 服务器的流量经过代理。 |
|  |  | ja | オフのときはまずハブに直接接続し、つながらない場合だけプロキシを使います。その後は2分ごとに直接接続が戻ったかを確認します。プロキシを通るのはPersonaからハブへの通信だけです。 | オフのときはまず Persona サーバーに直接接続し、つながらない場合だけプロキシを使います。その後は2分ごとに直接接続が戻ったかを確認します。プロキシを通るのはPersonaから Persona サーバーへの通信だけです。 |
| `When off, the app connects to the hub directly first and only uses the SSH tunnel if that fails. The tunnel is rebuilt when the iPhone app returns to the foreground.` | Settings › Persona server › SSH tunnel, switch footer (Views/Settings/SSHTunnelView.swift:141) | en | When off, the app connects to the hub directly first and only uses the SSH tunnel if that fails. The tunnel is rebuilt when the iPhone app returns to the foreground. | When off, the app connects to the Persona server directly first and only uses the SSH tunnel if that fails. The tunnel is rebuilt when the iPhone app returns to the foreground. |
|  |  | zh-Hans | 关闭时先直连 hub，连不上才走 SSH 隧道。iPhone 回到前台时隧道会重新建立。 | 关闭时先直连 Persona 服务器，连不上才走 SSH 隧道。iPhone 回到前台时隧道会重新建立。 |
|  |  | ja | オフのときはまずハブに直接接続し、つながらない場合だけSSHトンネルを使います。iPhoneでアプリがフォアグラウンドに戻るとトンネルを再確立します。 | オフのときはまず Persona サーバーに直接接続し、つながらない場合だけSSHトンネルを使います。iPhoneでアプリがフォアグラウンドに戻るとトンネルを再確立します。 |
| `When off, the hub is tried directly first and the tunnel is used only if that fails. Only Persona's traffic to the hub goes through it; other apps aren't affected. The tunnel disconnects when Persona goes to the background and reconnects when it comes back.` | Settings › Persona server › in-app tunnel, switch footer (Views/Settings/InAppTunnelView.swift:76) | en | When off, the hub is tried directly first and the tunnel is used only if that fails. Only Persona's traffic to the hub goes through it; other apps aren't affected. The tunnel disconnects when Persona goes to the background and reconnects when it comes back. | When off, the Persona server is tried directly first and the tunnel is used only if that fails. Only Persona's traffic to the Persona server goes through it; other apps aren't affected. The tunnel disconnects when Persona goes to the background and reconnects when it comes back. |
|  |  | zh-Hans | 关闭时先直连 hub，连不上才走隧道。只有 Persona 连 hub 的流量经过它，其他 App 不受影响；Persona 进后台时隧道断开，回到前台再连上。 | 关闭时先直连 Persona 服务器，连不上才走隧道。只有 Persona 连 Persona 服务器的流量经过它，其他 App 不受影响；Persona 进后台时隧道断开，回到前台再连上。 |
|  |  | ja | オフのときはまず hub に直接接続し、つながらない場合だけトンネルを使います。トンネルを通るのは Persona から hub への通信だけで、ほかのアプリには影響しません。Persona がバックグラウンドに入るとトンネルは切断され、フォアグラウンドに戻ると再接続します。 | オフのときはまず Persona サーバーに直接接続し、つながらない場合だけトンネルを使います。トンネルを通るのは Persona から Persona サーバーへの通信だけで、ほかのアプリには影響しません。Persona がバックグラウンドに入るとトンネルは切断され、フォアグラウンドに戻ると再接続します。 |
| `When on, the Claude Code sessions Persona starts on this computer send their replies while Claude writes them, so this app and the web show the text sooner. The cost: in this computer's terminal, replies appear a few lines at a time instead of word by word. The hub keeps this switch, not ~/.claude/settings.json; with “Apply to All Online Machines” on above, the other online computers change too. A change applies to sessions started after it; a session that is already running changes once Claude restarts.` | a computer's Claude Code settings, live replies footer (Views/Settings/LiveRepliesSection.swift:38, shown from ClaudeSettingsView.swift:83) | en | When on, the Claude Code sessions Persona starts on this computer send their replies while Claude writes them, so this app and the web show the text sooner. The cost: in this computer's terminal, replies appear a few lines at a time instead of word by word. The hub keeps this switch, not ~/.claude/settings.json; with “Apply to All Online Machines” on above, the other online computers change too. A change applies to sessions started after it; a session that is already running changes once Claude restarts. | When on, the Claude Code sessions Persona starts on this computer send their replies while Claude writes them, so this app and the web show the text sooner. The cost: in this computer's terminal, replies appear a few lines at a time instead of word by word. The Persona server keeps this switch, not ~/.claude/settings.json; with “Apply to All Online Machines” on above, the other online computers change too. A change applies to sessions started after it; a session that is already running changes once Claude restarts. |
|  |  | zh-Hans | 开着时，Persona 在这台电脑上启动的 Claude Code 会话会边写边把回复发出来，App 和网页上更早看到文字；代价是这台电脑终端里的回复会按行显示（一次几行），而不是逐字出现。这个开关存在 hub 上，不改 ~/.claude/settings.json；打开上面的「同时改所有在线机器」时，其他在线的电脑也一起改。改动对之后启动的会话生效，已经开着的会话要等 Claude 重启后才变。 | 开着时，Persona 在这台电脑上启动的 Claude Code 会话会边写边把回复发出来，App 和网页上更早看到文字；代价是这台电脑终端里的回复会按行显示（一次几行），而不是逐字出现。这个开关存在 Persona 服务器上，不改 ~/.claude/settings.json；打开上面的「同时改所有在线机器」时，其他在线的电脑也一起改。改动对之后启动的会话生效，已经开着的会话要等 Claude 重启后才变。 |
|  |  | ja | オンにすると、Persona がこのコンピューターで起動した Claude Code セッションは Claude が書いている途中の返信を送るため、このアプリと Web で文字を早く確認できます。代わりに、このコンピューターのターミナルでは返信が一語ずつではなく数行ずつ表示されます。この設定はハブに保存され、~/.claude/settings.json は変更しません。上の「オンラインのすべてのマシンに適用」がオンのときは、ほかのオンラインのコンピューターも一緒に変わります。変更はその後に起動したセッションに適用され、実行中のセッションは Claude を再起動すると切り替わります。 | オンにすると、Persona がこのコンピューターで起動した Claude Code セッションは Claude が書いている途中の返信を送るため、このアプリと Web で文字を早く確認できます。代わりに、このコンピューターのターミナルでは返信が一語ずつではなく数行ずつ表示されます。この設定は Persona サーバーに保存され、~/.claude/settings.json は変更しません。上の「オンラインのすべてのマシンに適用」がオンのときは、ほかのオンラインのコンピューターも一緒に変わります。変更はその後に起動したセッションに適用され、実行中のセッションは Claude を再起動すると切り替わります。 |
| `When the daily sync starts, in the hub's time.` | Settings › Lark sync, sync time caption (Views/Settings/LarkSyncSection.swift:63) | en | When the daily sync starts, in the hub's time. | When the daily sync starts, in the Persona server's time. |
|  |  | zh-Hans | 每天开始同步的时间，按 hub 所在机器的时间。 | 每天开始同步的时间，按运行 Persona 服务器的电脑的时间。 |
|  |  | ja | 毎日の同期を始める時刻です（ハブのマシンの時刻）。 | 毎日の同期を始める時刻です（Persona サーバーを動かしているコンピューターの時刻）。 |
| `Which machine sends this connection’s requests. Choose one of your computers when the hub can’t reach the provider and that computer can; it must be online when a request goes out.` | provider wizard, Send Through picker footer (Views/Settings/ProviderWizardView.swift:768) | en | Which machine sends this connection’s requests. Choose one of your computers when the hub can’t reach the provider and that computer can; it must be online when a request goes out. | Which computer sends this connection’s requests. Choose one of your computers when the Persona server can’t reach the provider and that computer can; it must be online when a request goes out. |
|  |  | zh-Hans | 由哪台机器把这个接入的请求发给供应商。hub 连不上供应商、而你的某台电脑能连上时，选那台电脑；发请求时它得在线。 | 由哪台电脑把这个接入的请求发给供应商。Persona 服务器连不上供应商、而你的某台电脑能连上时，选那台电脑；发请求时它得在线。 |
|  |  | ja | この接続のリクエストをどのマシンから送るかを選びます。ハブからプロバイダーに届かず、お使いのコンピューターからは届く場合はそのコンピューターを選んでください。リクエストを送るときはオンラインである必要があります。 | この接続のリクエストをどのコンピューターから送るかを選びます。Persona サーバーからプロバイダーに届かず、お使いのコンピューターからは届く場合はそのコンピューターを選んでください。リクエストを送るときはオンラインである必要があります。 |
| `While the extension is on, this Mac won't lock when idle, so anyone sitting at it can use it. This turns itself off after 30 minutes without the hub.` | computer detail, Mac no-lock warning (Views/Machines/ComputerSection.swift:305) | en | While the extension is on, this Mac won't lock when idle, so anyone sitting at it can use it. This turns itself off after 30 minutes without the hub. | While the extension is on, this Mac won't lock when idle, so anyone sitting at it can use it. This turns itself off after 30 minutes without the Persona server. |
|  |  | zh-Hans | 打开后这台 Mac 在扩展开着时一直不会因为空闲锁屏，坐在它前面的人能直接用它。和 hub 断开 30 分钟后自动恢复。 | 打开后这台 Mac 在扩展开着时一直不会因为空闲锁屏，坐在它前面的人能直接用它。和 Persona 服务器断开 30 分钟后自动恢复。 |
|  |  | ja | オンにすると、拡張機能が有効な間このMacはアイドル時にロックされず、前に座った人がそのまま使えます。ハブとの接続が30分切れると自動的に元に戻ります。 | オンにすると、拡張機能が有効な間このMacはアイドル時にロックされず、前に座った人がそのまま使えます。Persona サーバーとの接続が30分切れると自動的に元に戻ります。 |
| `With Match System, Persona uses Simplified Chinese when your first system language is any Chinese (Traditional too), Japanese for Japanese, and English for everything else. Apple Watch, the Dynamic Island and widgets follow this setting, and so do notifications and the assistant's replies from your hub.` | Settings › Language footer (Views/Settings/LanguageSettingsView.swift:29) | en | With Match System, Persona uses 简体中文 when your first system language is any Chinese (Traditional too), 日本語 for Japanese, and English for everything else. Apple Watch, the Dynamic Island and widgets follow this setting, and so do notifications and the assistant's replies from your hub. | With Match System, Persona uses 简体中文 when your first system language is any Chinese (Traditional too), 日本語 for Japanese, and English for everything else. Apple Watch, the Dynamic Island and widgets follow this setting, and so do notifications and the assistant's replies from your Persona server. |
|  |  | zh-Hans | 跟随系统时：系统的第一语言是中文（含繁体）就用简体中文，日文用日本語，其他都用 English。Apple Watch、灵动岛和小组件跟着这里，hub 发来的通知和助手的回答也用这种语言。 | 跟随系统时：系统的第一语言是中文（含繁体）就用简体中文，日文用日本語，其他都用 English。Apple Watch、灵动岛和小组件跟着这里，Persona 服务器发来的通知和助手的回答也用这种语言。 |
|  |  | ja | 「システムと同じ」では、システムの第一言語が中国語（繁体字を含む）なら简体中文、日本語なら日本語、それ以外はEnglishを使います。Apple Watch、Dynamic Island、ウィジェットもこの設定に従い、ハブからの通知やアシスタントの返信もこの言語になります。 | 「システムと同じ」では、システムの第一言語が中国語（繁体字を含む）なら简体中文、日本語なら日本語、それ以外はEnglishを使います。Apple Watch、Dynamic Island、ウィジェットもこの設定に従い、Persona サーバーからの通知やアシスタントの返信もこの言語になります。 |
| `You're online but can't reach the hub (the hub machine may be off, asleep, or offline). Persona keeps retrying automatically.` | connection status explanation under the title (Views/ConnectionTitle.swift:170) | en | You're online but can't reach the hub (the hub machine may be off, asleep, or offline). Persona keeps retrying automatically. | You're online but can't reach the Persona server (the computer running it may be off, asleep, or offline). Persona keeps retrying automatically. |
|  |  | zh-Hans | 有网络，但连不上 hub（它所在的机器可能关机、休眠或断网）。会一直自动重试。 | 有网络，但连不上 Persona 服务器（运行它的电脑可能关机、休眠或断网）。会一直自动重试。 |
|  |  | ja | ネットワークには接続されていますが、ハブに接続できません（ハブのマシンが電源オフ、スリープ、またはオフラインの可能性があります）。自動で再試行し続けます。 | ネットワークには接続されていますが、Persona サーバーに接続できません（Persona サーバーを動かしているコンピューターが電源オフ、スリープ、またはオフラインの可能性があります）。自動で再試行し続けます。 |
| `Your connection to the hub needs to sign in again.` | port forwarding error, Code (Code/PortForwarder.swift:58) | en | Your connection to the hub needs to sign in again. | Your connection to the Persona server needs to sign in again. |
|  |  | zh-Hans | 与 hub 的连接需要重新登录，请重连后再试。 | 与 Persona 服务器的连接需要重新登录，请重连后再试。 |
|  |  | ja | ハブへの接続に再サインインが必要です。再接続してからもう一度お試しください。 | Persona サーバーへの接続に再サインインが必要です。再接続してからもう一度お試しください。 |
| `Your hub doesn't take items from Shortcuts yet. Update it, then try again.` | Shortcuts / notification action error (Intents/HandleNotificationIntent.swift:203) | en | Your hub doesn't take items from Shortcuts yet. Update it, then try again. | Your Persona server doesn't take items from Shortcuts yet. Update it, then try again. |
|  |  | zh-Hans | 你的 hub 还不接收快捷指令发来的内容。请先更新 hub 再试。 | 你的 Persona 服务器还不接收快捷指令发来的内容。请先更新 Persona 服务器再试。 |
|  |  | ja | お使いの hub はまだショートカットからの項目を受け取れません。hub を更新してからもう一度お試しください。 | お使いの Persona サーバーはまだショートカットからの項目を受け取れません。Persona サーバーを更新してからもう一度お試しください。 |
| `Your sidebar reflects the pages available on this hub.` | Settings › sidebar pages footer (Features/NavigationSchedules/SidebarPagesSettingsView.swift:222) | en | Your sidebar reflects the pages available on this hub. | Your sidebar reflects the pages available on this Persona server. |
|  |  | zh-Hans | 侧边栏会显示当前 Hub 可用的页面。 | 侧边栏会显示当前 Persona 服务器可用的页面。 |
|  |  | ja | サイドバーにはこのハブで利用可能なページが表示されます。 | サイドバーにはこの Persona サーバーで利用可能なページが表示されます。 |
| `Your sign-in is stored encrypted on the hub and deleted when you sign out.` | Settings › Connectors, sign-in footer (Views/Settings/ConnectorsViews.swift:96) | en | Your sign-in is stored encrypted on the hub and deleted when you sign out. | Your sign-in is stored encrypted on the Persona server and deleted when you sign out. |
|  |  | zh-Hans | 登录状态加密存在 hub 上，退出登录时删掉。 | 登录状态加密存在 Persona 服务器上，退出登录时删掉。 |
|  |  | ja | ログイン状態は暗号化してハブに保存され、ログアウトすると削除されます。 | ログイン状態は暗号化して Persona サーバーに保存され、ログアウトすると削除されます。 |
| `Your unsaved edits are still preserved here. Refresh the latest values from the hub, then choose how to continue before saving again. [Integrations Conflict]` | integration editor, conflict notice (Features/Integrations/IntegrationEditorSheet.swift:199) | en | Your unsaved edits are still preserved here. Refresh the latest values from the hub, then choose how to continue before saving again. | Your unsaved edits are still preserved here. Refresh the latest values from the Persona server, then choose how to continue before saving again. |
|  |  | zh-Hans | 你的本地修改草稿已完整保留。请先从 Hub 刷新最新值，再选择「采用最新」或「合并保留本地修改」后保存。 | 你的本地修改草稿已完整保留。请先从 Persona 服务器刷新最新值，再选择「采用最新」或「合并保留本地修改」后保存。 |
|  |  | ja | 未保存の編集内容はそのまま保持されています。ハブから最新の値を読み込み、「最新を採用」または「ローカル編集を保持して統合」を選んでから再保存してください。 | 未保存の編集内容はそのまま保持されています。Persona サーバーから最新の値を読み込み、「最新を採用」または「ローカル編集を保持して統合」を選んでから再保存してください。 |
| `“%@” isn’t on this phone yet. Connect to the hub, then choose it.` | Settings › Avatar, choose error (Persona/PersonaStore.swift:337) | en | “%@” isn’t on this phone yet. Connect to the hub, then choose it. | “%@” isn’t on this phone yet. Connect to the Persona server, then choose it. |
|  |  | zh-Hans | 「%@」还没下载到手机上：连上 hub 后再选 | 「%@」还没下载到手机上：连上 Persona 服务器后再选 |
|  |  | ja | 「%@」はまだこの iPhone にありません。hub に接続してから選んでください。 | 「%@」はまだこの iPhone にありません。Persona サーバーに接続してから選んでください。 |

## Kept as they are

Three Settings search keywords keep "hub" on purpose, so people who learned the old name still find the page; four labels appear only in Debug builds or a developer page:

- `A replay plays on this iPhone only: nothing goes to your hub, nothing is transcribed and no minutes are written. Tapes stay on this iPhone, out of backups, and are deleted when Developing Persona is turned off.`
- `Hub Connection [Debug Info]`
- `Hub Version [Debug Info]`
- `Hub [Debug Info]`
- `settings.search.hubs`
- `settings.search.meetings`
- `settings.search.version`

43 entries no Swift code reads any more are left for a separate change that removes them without rewording.
