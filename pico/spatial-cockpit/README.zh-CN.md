# Persona 空间指挥舱（PICO OS 6 原型）

[English](README.md)

基于 PICO Spatial SDK 6.3.4 的原型，面向同时驱动多个编程 Agent 的人。当某个 Agent 停下来请求确认（数据库迁移、删除缓存等）时，
它的 3D 光球会变成蓝色并缓缓脉动，提示音**从光球所在的方位传来**。顺着声音转头、注视光球，右手捏合即允许，左手捏合（或双手旋拧）即拒绝；
也可以直接用语音下令。

面向人群：Persona 的 **Agents** 侧（直接与 Claude Code 等 Agent 协作的人）。它是与 `android/spacepro` 中 PICO Space Pro 客户端
（`docs/android/pico-space-pro.md`）并列的独立原型，不替代它，也不改变本仓库的任何其他构建。

## 包含什么

| 容器 | 形态 | 尺寸 | 作用 |
| --- | --- | --- | --- |
| `Default` | `DefaultWindowContainer`，平面，玻璃材质 | 1280 × 860 dp，正前方 | 按项目分组的总览、Needs You 待确认队列（`Subwindow`）、工具栏 |
| `agent_window` | `WindowContainer`，平面，每个 Agent 一扇（`tag = agentId`） | 680 × 900 dp | 单个 Agent：对话、步骤、确认卡、语音与快捷指令 |
| `orb_radar_volume` | `WindowContainer`，体积窗口 | 1180 × 540 × 920 dp | ECS 驱动的 3D 状态光球（`OrbPulseSystem`） |
| `mr_command_stage` | `Stage`，混合现实 | 半径 1.4 m，−52° 至 +52° 环绕弧 | 光球环绕在真实书桌前方，叠加紧凑 HUD |

- **状态颜色**：橙色运行中，蓝色脉动 = 等待你确认，翠绿已完成，珊瑚红异常。
- **方位提示音**：每颗光球挂载 `ObjectAudioComponent`（平方反比衰减 + 指向性）。未打开 3D 容器时，按 `sin(方位角)` 做双声道声像兜底。
- **注视与手势**：`EyeTrackingProvider`（无眼动时降级为 `HMDTrackingProvider`）选中视线 17.5° 以内的光球。右手捏合（≥ 0.80）允许，
  左手捏合或旋拧 ≥ 18° 拒绝；捏合需松开后才能再次触发，两次决定至少间隔 700 ms。
- **可移动体积窗口**：点选实际光球，再按允许或拒绝。窗口位置独立于全景舞台，单靠转头不能在小窗中选中或批准请求。
- **安全**：在 MR 舞台中单击光球只会直接批准低、中风险请求。**高风险**请求单击只会聚焦，需要明确操作（允许按钮、语音指令，或注视 + 右手捏合）。
  「不允许」「don't allow」「許可しない」等否定说法一律按拒绝处理（`VoiceIntent`）。
- **模拟器可用**：转头滑块（−60° 至 +60°）、捏合按钮和示例语音指令，让每个流程在没有眼手追踪的 PICO 模拟器上也能跑通。
- **多语言**：全部文案位于 `res/values*/`，提供英文、简体中文、日文。领域层和数据层从不拼接显示文案，只返回由 UI 解析的 `UiText`
  键（`domain/text/UiText.kt`）。

## 构建与运行

本工程是独立的 Gradle 构建（Gradle 9.8.2、AGP 9.5.0、Kotlin 2.4.21、JDK 17，与 `android/` 中基于 PICO Spatial BOM 6.3.4
构建 `:spacepro` 的版本一致），`android/settings.gradle.kts` 不包含它。

```bash
cd pico/spatial-cockpit
# 需要安装 platform 35 的 Android SDK；local.properties 不要提交。
echo "sdk.dir=<你的 Android SDK 路径>" > local.properties

./gradlew testDebugUnitTest assembleDebug

# PICO 模拟器或头显（applicationId 默认为 com.example.persona.spatialcockpit）
npx @picoxr/pico-cli emulator start
npx @picoxr/pico-cli emulator input mode eye_hand
npx @picoxr/pico-cli app install app/build/outputs/apk/debug/app-debug.apk
npx @picoxr/pico-cli app launch com.example.persona.spatialcockpit
```

构建属性（写在 `~/.gradle/gradle.properties` 或用 `-P…` 传入，切勿提交）：

| 属性 | 默认值 | 含义 |
| --- | --- | --- |
| `personaSpatialCockpitApplicationId` | `com.example.persona.spatialcockpit` | 你注册的 applicationId |
| `personaSpatialCockpitHubUrl` | 空 | Persona hub 地址（见下文） |

`python3 scripts/generate_assets.py` 仅用 Python 标准库重新生成提示音与分层启动图标。

### 启动主题

PICO OS 6.3 通过 `LaunchActivity`（`SpatialLaunchActivity`）启动空间应用。application 与每个 activity 都必须使用
`Theme.SpatialApp`（父主题 `android:Theme.Translucent.NoTitleBar.Fullscreen`）；不透明或 AppCompat 主题会导致启动即崩溃。
`ManifestThemeTest` 会守住这一点。

## 连接 Persona hub

原型默认运行内置演示（`MockAgentGateway`）。`HttpAgentGateway` 是连接真实 hub 的契约，**目前不会发送任何请求**：
在拥有合法地址、hub 令牌和传输实现之前，它会拒绝所有调用。

- **地址**：`personaSpatialCockpitHubUrl`，例如 `https://<hub 地址>`。仅当 hub 位于你自己的网络（回环、`10.x`、`172.16–31.x`、
  `192.168.x`、链路本地、IPv6 ULA、`.local`）时才接受 `http://`。含用户信息（`https://user:pass@…`）、查询参数或片段的地址会被拒绝
  （`HubEndpointConfig`）。
- **令牌**：从不写入 APK，也从不记录日志。`HubCredentials` 在每次请求时提供；日志和界面上只出现 `scheme://host:port`
  （`HubEndpointConfig.redacted()`）。
- **后续工作**（不在本原型内）：基于 hub 协议（`docs/protocol/protocol.md`）的传输实现、通过配对获取令牌并存入 Android Keystore、
  以及允许局域网 `http://` 的网络安全配置。`android/spacepro` 已实现配对和 hub 客户端，可作参考。

## 测试

在 PICO 6.3 模拟器中，如果模拟眼手点击落在上一个控件上，可改用右手控制器点选体积窗口中的光球。
选中蓝色光球后应显示任务与风险，待确认数量不变。拒绝请求后，确认按钮变为不可用，再关闭小窗。
在 MR 舞台上注视另一个等待中的智能体 300 毫秒，核对名称、任务和风险后再批准。切到夜间场景复测。

`./gradlew testDebugUnitTest` 运行纯 JVM 单元测试：

- `SpatialCockpitClosedLoopTest`：演示剧本，各输入方式的允许 / 拒绝，过期与未知的确认，否定语音，普通指令不解除阻塞，
  基于时钟的等待时长，倍速限制，重置，注视锥角，请求标识，静态轨道姿态，捏合锁存与冷却，光球单击的风险规则，hub 网关拒绝外发。
- `HubEndpointConfigTest`：hub 地址的接受与拒绝，令牌脱敏。
- `VoiceIntentTest`：英文、中文、日文的允许 / 拒绝 / 其他。
- `UiTextTest`：嵌套文案渲染、方位、光球位置。
- `CockpitStringsTest`：每个键三种语言齐全且占位符一致，英文回退资源与 Kotlin 源码中没有中日文。
- `ManifestThemeTest`：启动主题与默认窗口。

## 设计说明

一页设计见 [docs/design.md](docs/design.md)，3 分钟演示脚本见 [docs/pitch.md](docs/pitch.md)（英文）。

## 许可证

与本仓库其他部分相同：见 [LICENSE](../../LICENSE)。
