// Semantic native colors; appearance resources own the light and dark variants.
@ObservedV2
class NativeColors {
  @Trace styleID: string = 'glass';
  @Trace stylePage: string = '';
  @Trace styleCard: string = '';
  @Trace styleEdge: string = '';
  @Trace styleShadow: string = '';
  @Trace interfaceAccent: string = '#007AFF';
  get hasCustomAccent(): boolean { return this.interfaceAccent !== '#007AFF'; }
  get accentWell():string { return '#1F'+this.interfaceAccent.slice(1); }
  get recapTint():string { return '#14'+this.interfaceAccent.slice(1); }
  get surface(): ResourceColor { return this.styleCard || $r('app.color.persona_surface'); }
  readonly codeCanvas: ResourceColor = $r('app.color.persona_code_canvas');
  readonly inlineCodeInk: ResourceColor = $r('app.color.persona_inline_code_ink');
  readonly codeHunk: ResourceColor = $r('app.color.persona_code_hunk');
  readonly diffAdded: ResourceColor = $r('app.color.persona_diff_added');
  readonly diffRemoved: ResourceColor = $r('app.color.persona_diff_removed');
  readonly diffModified: ResourceColor = $r('app.color.persona_diff_modified');
  readonly codeAddedFill: ResourceColor = $r('app.color.persona_code_added_fill');
  readonly codeRemovedFill: ResourceColor = $r('app.color.persona_code_removed_fill');
  get canvas(): ResourceColor { return this.stylePage || $r('app.color.persona_canvas'); }
  readonly planSurface: ResourceColor = $r('app.color.persona_plan_surface');
  readonly planBorder: ResourceColor = $r('app.color.persona_plan_border');
  readonly planSecondary: ResourceColor = $r('app.color.persona_plan_secondary');
  readonly planCurrent: ResourceColor = $r('app.color.persona_plan_current');
  get grouped(): ResourceColor { return this.stylePage || $r('app.color.persona_grouped'); }
  get sheetBackground(): ResourceColor { return this.stylePage || $r('app.color.persona_sheet_background'); }
  get sheetCard(): ResourceColor { return this.styleCard || $r('app.color.persona_sheet_card'); }
  get readinessSurface(): ResourceColor { return this.styleCard || $r('app.color.phone_readiness_surface'); }
  get readinessControl(): ResourceColor { return this.styleCard || $r('app.color.phone_readiness_pill'); }
  get readinessEdge(): ResourceColor { return this.styleEdge || $r('app.color.phone_readiness_edge'); }
  readonly sheetControl: ResourceColor = $r('app.color.persona_sheet_control');
  get listBackground(): ResourceColor { return this.stylePage || $r('app.color.persona_list_background'); }
  card(elevated: boolean): ResourceColor { return elevated ? this.sheetCard : this.surface; }
  listGroup(elevated: boolean): ResourceColor { return elevated ? this.sheetBackground : this.grouped; }
  readonly ink: ResourceColor = $r('app.color.persona_ink');
  readonly progress: ResourceColor = $r('app.color.persona_progress_text');
  /** Inline code in replies: the body ink and the secondary ink blended 55:45 (DESIGN_SYSTEM 3.11). */
  readonly inlineCode: ResourceColor = $r('app.color.persona_inline_code_ink');
  readonly reference: ResourceColor = $r('app.color.persona_reference');
  readonly activity: ResourceColor = $r('app.color.persona_activity');
  readonly secondary: ResourceColor = $r('app.color.persona_secondary');
  readonly tertiary: ResourceColor = $r('app.color.project_card_tertiary');
  readonly tertiaryFill: ResourceColor = $r('app.color.machine_session_avatar_fill');
  @Trace action: ResourceColor = $r('sys.color.comp_background_emphasize');
  @Trace onAction: ResourceColor = $r('sys.color.font_on_primary');
  @Trace link: ResourceColor = $r('sys.color.font_emphasize');
  @Trace iconAccent: ResourceColor = $r('sys.color.icon_emphasize');
  readonly prominentRim: ResourceColor = $r('app.color.phone_prominent_rim');
  @Trace systemControls: boolean = false;
  @Computed get phoneDrawerSurface(): ResourceColor {
    return this.systemControls && this.styleID === 'glass' ? $r('app.color.persona_phone_drawer_surface') : this.surface;
  }
  @Computed get phoneDrawerSelection(): ResourceColor {
    return this.systemControls && this.styleID === 'glass' ? $r('app.color.persona_phone_drawer_selection') : this.control;
  }
  @Trace selectedAccentInk: ResourceColor = $r('sys.color.font_emphasize');
  @Computed get selectedFilterFill(): ResourceColor { return this.systemControls ? $r('app.color.phone_filter_fill') : this.selection; }
  @Computed get selectedFilterInk(): ResourceColor { return this.systemControls ? $r('app.color.phone_filter_ink') : this.selectedAccentInk; }
  readonly control: ResourceColor = $r('app.color.persona_control');
  readonly selection: ResourceColor = $r('app.color.persona_selection');
  readonly question: ResourceColor = $r('app.color.persona_question');
  readonly needs: ResourceColor = $r('app.color.persona_needs');
  readonly working: ResourceColor = $r('app.color.persona_working');
  readonly unread: ResourceColor = $r('app.color.persona_unread');
  readonly needsMark: ResourceColor = $r('app.color.persona_needs_mark');
  readonly workingMark: ResourceColor = $r('app.color.persona_working_mark');
  readonly unreadMark: ResourceColor = $r('app.color.persona_unread_mark');
  readonly diffAddedBackground: ResourceColor = $r('app.color.persona_diff_added_background');
  readonly diffRemovedBackground: ResourceColor = $r('app.color.persona_diff_removed_background');
  readonly positive: ResourceColor = $r('app.color.persona_positive');
  readonly codeKeyword: ResourceColor = $r('app.color.persona_code_keyword');
  readonly codeString: ResourceColor = $r('app.color.persona_code_string');
  readonly codeLiteral: ResourceColor = $r('app.color.persona_code_literal');
  readonly divider: ResourceColor = $r('app.color.persona_divider');
  readonly danger: ResourceColor = $r('app.color.persona_danger');
  readonly ai: ResourceColor = $r('app.color.persona_ai');
  readonly teal: ResourceColor = $r('app.color.persona_teal');
  readonly subtle: ResourceColor = $r('app.color.persona_subtle');
  readonly glassRim: ResourceColor = $r('app.color.persona_glass_rim');
  readonly glassSurface: ResourceColor = $r('app.color.persona_glass_surface');
  readonly heroGlow: ResourceColor = $r('app.color.persona_hero_glow');
  readonly heroGlowAlt: ResourceColor = $r('app.color.persona_hero_glow_alt');
  readonly needsWash: ResourceColor = $r('app.color.persona_needs_wash');
  readonly workingWash: ResourceColor = $r('app.color.persona_working_wash');
  readonly unreadWash: ResourceColor = $r('app.color.persona_unread_wash');
  readonly chip: ResourceColor = $r('app.color.persona_control');
  readonly positiveWash: ResourceColor = $r('app.color.persona_unread_wash');
  readonly dangerWash: ResourceColor = $r('app.color.persona_danger_wash');
  readonly aiWash: ResourceColor = $r('app.color.persona_ai_wash');
  readonly tealWash: ResourceColor = $r('app.color.persona_teal_wash');
  readonly pressOverlay: ResourceColor = $r('app.color.persona_press_overlay');
  readonly elevatedGlass: ResourceColor = $r('app.color.persona_elevated_glass');
  readonly hairlineGlass: ResourceColor = $r('app.color.persona_hairline_glass');
  readonly toastSurface: ResourceColor = $r('app.color.persona_toast_surface');
  readonly codeSurface: ResourceColor = $r('app.color.persona_code_surface');
  readonly subtleScrim: ResourceColor = $r('app.color.persona_subtle_scrim');
  // The chat photo viewer's dark backdrop and its translucent controls, the same in light and dark.
  readonly photoViewerBackdrop: ResourceColor = $r('app.color.persona_photo_viewer_backdrop');
  readonly photoViewerControl: ResourceColor = $r('app.color.persona_photo_viewer_control');
  // The badge marking an image thumbnail in a chat, over the picture itself.
  readonly mediaBadge: ResourceColor = $r('app.color.persona_media_badge');
  // Translucent control fill over the black full-screen remote desktop, the same in light and dark.
  readonly viewerControl: ResourceColor = $r('app.color.persona_viewer_control');
  readonly floatingShadow: ResourceColor = $r('app.color.persona_floating_shadow');
  readonly healthRose: ResourceColor = $r('app.color.persona_health_rose');
  readonly healthRoseWash: ResourceColor = $r('app.color.persona_health_rose_wash');
  readonly healthWater: ResourceColor = $r('app.color.persona_health_water');
  readonly healthWaterWash: ResourceColor = $r('app.color.persona_health_water_wash');
  readonly healthProtein: ResourceColor = $r('app.color.persona_health_protein');
  readonly healthProteinWash: ResourceColor = $r('app.color.persona_health_protein_wash');
  readonly healthActionSurface: ResourceColor = $r('app.color.persona_health_action_surface');
  readonly chartBlue: ResourceColor = $r('app.color.persona_chart_blue');
  readonly indigo: ResourceColor = $r('app.color.persona_indigo');
  readonly onActionWash: ResourceColor = $r('app.color.persona_on_action_wash');
  readonly mutedInk: ResourceColor = $r('app.color.persona_muted_ink');
  readonly secondaryGlassInk: ResourceColor = $r('app.color.persona_secondary_glass_ink');
  readonly surfaceTransparent: ResourceColor = $r('app.color.persona_surface_transparent');
  readonly groupedTransparent: ResourceColor = $r('app.color.persona_grouped_transparent');
  readonly sheetBackgroundTransparent: ResourceColor = $r('app.color.persona_sheet_transparent');
  readonly codeSurfaceTransparent: ResourceColor = $r('app.color.persona_code_surface_transparent');
  readonly codeCanvasTransparent: ResourceColor = $r('app.color.persona_code_canvas_transparent');
  readonly canvasFogStart: ResourceColor = $r('app.color.persona_canvas_fog_start');
  readonly canvasFogEnd: ResourceColor = $r('app.color.persona_canvas_fog_end');
  readonly pairControlRim: ResourceColor = $r('app.color.persona_pair_control_rim');
  readonly pairSegmentActive: ResourceColor = $r('app.color.persona_pair_segment_active');
  readonly pairSegmentTrack: ResourceColor = $r('app.color.persona_pair_segment_track');
  readonly liftScrim: ResourceColor = $r('app.color.persona_lift_scrim');
  readonly liftShadow: ResourceColor = $r('app.color.persona_lift_shadow');
  readonly knowledgeNeutral: ResourceColor = $r('app.color.persona_knowledge_neutral');
  readonly knowledgeAttentionWash: ResourceColor = $r('app.color.persona_knowledge_attention_wash');
  readonly knowledgeWorkingWash: ResourceColor = $r('app.color.persona_knowledge_working_wash');
  readonly knowledgeBlueWash: ResourceColor = $r('app.color.persona_knowledge_blue_wash');
  readonly knowledgeNeutralWash: ResourceColor = $r('app.color.persona_knowledge_neutral_wash');
  readonly exportCardLightBg: ResourceColor = $r('app.color.export_card_light_bg');
  readonly exportCardLightSurface: ResourceColor = $r('app.color.export_card_light_surface');
  readonly exportCardLightInk: ResourceColor = $r('app.color.export_card_light_ink');
  readonly exportCardLightSecondary: ResourceColor = $r('app.color.export_card_light_secondary');
  readonly exportCardLightBubble: ResourceColor = $r('app.color.export_card_light_bubble');
  readonly exportCardLightOnBubble: ResourceColor = $r('app.color.export_card_light_on_bubble');
  readonly exportCardLightBorder: ResourceColor = $r('app.color.export_card_light_border');
  readonly exportCardDarkBg: ResourceColor = $r('app.color.export_card_dark_bg');
  readonly exportCardDarkSurface: ResourceColor = $r('app.color.export_card_dark_surface');
  readonly exportCardDarkInk: ResourceColor = $r('app.color.export_card_dark_ink');
  readonly exportCardDarkSecondary: ResourceColor = $r('app.color.export_card_dark_secondary');
  readonly exportCardDarkBubble: ResourceColor = $r('app.color.export_card_dark_bubble');
  readonly exportCardDarkOnBubble: ResourceColor = $r('app.color.export_card_dark_on_bubble');
  readonly exportCardDarkBorder: ResourceColor = $r('app.color.export_card_dark_border');
  readonly exportCardLightBgTransparent: ResourceColor = $r('app.color.export_card_light_bg_transparent');
  readonly exportCardLightSurfaceTransparent: ResourceColor = $r('app.color.export_card_light_surface_transparent');
  readonly exportCardLightPress: ResourceColor = $r('app.color.export_card_light_press');
  readonly exportCardLightSelection: ResourceColor = $r('app.color.export_card_light_selection');
  readonly exportCardLightPositive: ResourceColor = $r('app.color.export_card_light_positive');
  readonly exportCardLightPositiveWash: ResourceColor = $r('app.color.export_card_light_positive_wash');
  readonly exportCardDarkBgTransparent: ResourceColor = $r('app.color.export_card_dark_bg_transparent');
  readonly exportCardDarkSurfaceTransparent: ResourceColor = $r('app.color.export_card_dark_surface_transparent');
  readonly exportCardDarkPress: ResourceColor = $r('app.color.export_card_dark_press');
  readonly exportCardDarkSelection: ResourceColor = $r('app.color.export_card_dark_selection');
  readonly exportCardDarkPositive: ResourceColor = $r('app.color.export_card_dark_positive');
  readonly exportCardDarkPositiveWash: ResourceColor = $r('app.color.export_card_dark_positive_wash');
  readonly exportCardLightDanger: ResourceColor = $r('app.color.export_card_light_danger');
  readonly exportCardLightCodeKeyword: ResourceColor = $r('app.color.export_card_light_code_keyword');
  readonly exportCardLightCodeString: ResourceColor = $r('app.color.export_card_light_code_string');
  readonly exportCardLightCodeLiteral: ResourceColor = $r('app.color.export_card_light_code_literal');
  readonly exportCardDarkDanger: ResourceColor = $r('app.color.export_card_dark_danger');
  readonly exportCardDarkCodeKeyword: ResourceColor = $r('app.color.export_card_dark_code_keyword');
  readonly exportCardDarkCodeString: ResourceColor = $r('app.color.export_card_dark_code_string');
  readonly exportCardDarkCodeLiteral: ResourceColor = $r('app.color.export_card_dark_code_literal');
  readonly messageSurfaceOwn: ResourceColor = $r('app.color.persona_message_surface_own');
  readonly beautifulRoundInk: ResourceColor = $r('app.color.persona_beautiful_round_ink');
  readonly composerRoundInk: ResourceColor = $r('app.color.persona_composer_round_ink');
  readonly beautifulRoundSymbol: ResourceColor = $r('app.color.persona_beautiful_round_symbol');
  readonly composerRoundSymbol: ResourceColor = $r('app.color.persona_composer_round_symbol');
  readonly beautifulToolInk: ResourceColor = $r('app.color.persona_beautiful_tool_ink');
  readonly composerToolInk: ResourceColor = $r('app.color.persona_composer_tool_ink');
  readonly beautifulSurface: ResourceColor = $r('app.color.persona_beautiful_surface');
  readonly beautifulComposerRim: ResourceColor = $r('app.color.persona_beautiful_composer_rim');
  readonly beautifulControl: ResourceColor = $r('app.color.persona_beautiful_control');
  readonly beautifulSegmentSurface: ResourceColor = $r('app.color.persona_beautiful_segment_surface');
  readonly beautifulSegmentRim: ResourceColor = $r('app.color.persona_beautiful_segment_rim');
  readonly peerActionShadow: ResourceColor = $r('app.color.persona_peer_action_shadow');
  readonly avatarHue0: ResourceColor = $r('app.color.persona_avatar_hue_0');
  readonly avatarHue1: ResourceColor = $r('app.color.persona_avatar_hue_1');
  readonly avatarHue2: ResourceColor = $r('app.color.persona_avatar_hue_2');
  readonly avatarHue3: ResourceColor = $r('app.color.persona_avatar_hue_3');
  readonly avatarHue4: ResourceColor = $r('app.color.persona_avatar_hue_4');
  readonly switcherOffline: ResourceColor = $r('app.color.persona_switcher_offline');
  readonly drawerShadow: ResourceColor = $r('app.color.persona_drawer_shadow');
  readonly decisionTopRim: ResourceColor = $r('app.color.persona_decision_top_rim');
  readonly spaceTabNeedsBorder: ResourceColor = $r('app.color.persona_space_tab_needs_border');
  readonly spaceTabWorkingBorder: ResourceColor = $r('app.color.persona_space_tab_working_border');
  readonly spaceTabUnreadBorder: ResourceColor = $r('app.color.persona_space_tab_unread_border');
  readonly patchAddedFill: ResourceColor = $r('app.color.persona_patch_added_fill');
  readonly patchRemovedFill: ResourceColor = $r('app.color.persona_patch_removed_fill');
  readonly buttonPrimaryShadow: ResourceColor = $r('app.color.persona_button_primary_shadow');
  readonly readinessShadow: ResourceColor = $r('app.color.persona_readiness_shadow');
  readonly swipeDangerBg: ResourceColor = $r('app.color.persona_swipe_danger_bg');
  readonly swipeWarningBg: ResourceColor = $r('app.color.persona_swipe_warning_bg');
  readonly swipePositiveBg: ResourceColor = $r('app.color.persona_swipe_positive_bg');
  readonly clayTopHighlight: ResourceColor = $r('app.color.persona_clay_top_highlight');
  readonly clayRim: ResourceColor = $r('app.color.persona_clay_rim');
  readonly beautifulAmbientShadow: ResourceColor = $r('app.color.persona_beautiful_ambient_shadow');
  readonly beautifulKeyShadow: ResourceColor = $r('app.color.persona_beautiful_key_shadow');
  readonly beautifulCardRing: ResourceColor = $r('app.color.persona_beautiful_card_ring');
  readonly beautifulRaisedRing: ResourceColor = $r('app.color.persona_beautiful_raised_ring');
  readonly beautifulSpecularTop: ResourceColor = $r('app.color.persona_beautiful_specular_top');
  readonly beautifulCapsuleSpecular: ResourceColor = $r('app.color.persona_beautiful_capsule_specular');
  readonly skeletonBase: ResourceColor = $r('app.color.persona_skeleton_base');
  readonly skeletonShimmer: ResourceColor = $r('app.color.persona_skeleton_shimmer');
  // v3.5 Borderless Seamless Flat + 90/8/2 semantic color palette for UI v14 & HTML cards.
  readonly v35Page: ResourceColor = $r('app.color.persona_v35_page');
  readonly v35Card: ResourceColor = $r('app.color.persona_v35_card');
  readonly v35Inset: ResourceColor = $r('app.color.persona_v35_inset');
  readonly v35ButtonBg: ResourceColor = $r('app.color.persona_v35_button_bg');
  readonly v35Wash: ResourceColor = $r('app.color.persona_v35_wash');
  readonly v35TileIdle: ResourceColor = $r('app.color.persona_v35_tile_idle');
  readonly v35Track: ResourceColor = $r('app.color.persona_v35_track');
  readonly v35FractionLine: ResourceColor = $r('app.color.persona_v35_fraction_line');
  readonly v35Ink: ResourceColor = $r('app.color.persona_v35_ink');
  readonly v35InkInverse: ResourceColor = $r('app.color.persona_v35_ink_inverse');
  readonly v35InkSecondary: ResourceColor = $r('app.color.persona_v35_ink_secondary');
  readonly v35InkTertiary: ResourceColor = $r('app.color.persona_v35_ink_tertiary');
  readonly v35SlateIndigo: ResourceColor = $r('app.color.persona_v35_slate_indigo');
  readonly v35SlateFormula: ResourceColor = $r('app.color.persona_v35_slate_formula');
  readonly v35SlateTileWash: ResourceColor = $r('app.color.persona_v35_slate_tile_wash');
  readonly v35SlateTileInk: ResourceColor = $r('app.color.persona_v35_slate_tile_ink');
  readonly v35OchreSand: ResourceColor = $r('app.color.persona_v35_ochre_sand');
  readonly v35OchreFormula: ResourceColor = $r('app.color.persona_v35_ochre_formula');
  readonly v35OchreWash: ResourceColor = $r('app.color.persona_v35_ochre_wash');
  readonly v35TealSage: ResourceColor = $r('app.color.persona_v35_teal_sage');
  readonly v35TealFormula: ResourceColor = $r('app.color.persona_v35_teal_formula');
  readonly v35TealFormulaWash: ResourceColor = $r('app.color.persona_v35_teal_formula_wash');
  readonly v35Terracotta: ResourceColor = $r('app.color.persona_v35_terracotta');
  readonly v35TerracottaWash: ResourceColor = $r('app.color.persona_v35_terracotta_wash');
  readonly v35Iris: ResourceColor = $r('app.color.persona_v35_iris');
  readonly v35IrisWash: ResourceColor = $r('app.color.persona_v35_iris_wash');
}

export const Colors: NativeColors = new NativeColors();
