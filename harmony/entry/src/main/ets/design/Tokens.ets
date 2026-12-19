// Shared Persona dimensions; system controls own their internal metrics and material.
export type PersonaTypeRole =
  | 'largeTitle'
  | 'display'
  | 'pageTitle'
  | 'navTitle'
  | 'cardTitle'
  | 'bodyUi'
  | 'bodyReading'
  | 'secondary'
  | 'sectionHeader'
  | 'caption'
  | 'label'
  | 'badge'
  | 'codeBlock'
  | 'inlineCode'
  | 'buttonPrimary'
  | 'buttonSecondary'
  | 'metricHero'
  | 'metricCompact';

export class Tokens {
  static readonly markdownTableCell: number = 160;
  static readonly tabularNumerals: string = '"tnum" 1';
  static readonly proportionalNumerals: string = '"pnum" 1';
  static readonly typeLargeTitle: number = 32;
  static readonly compactBreakpointVp: number = 380;
  static isCompactWidth(widthVp: number): boolean { return widthVp > 0 && widthVp <= Tokens.compactBreakpointVp; }
  static typeSize(role: PersonaTypeRole, compact: boolean = false): number {
    switch (role) {
      case 'largeTitle': return compact ? 28 : 32;
      case 'display': return compact ? 24 : 28;
      case 'pageTitle': return compact ? 20 : 22;
      case 'navTitle': return compact ? 16 : 17;
      case 'cardTitle': return compact ? 15.5 : 17;
      case 'bodyUi': return compact ? 15 : 16;
      case 'bodyReading': return compact ? 16 : 17;
      case 'secondary': return compact ? 14 : 15;
      case 'sectionHeader': return compact ? 12.5 : 13;
      case 'caption': return compact ? 12 : 13;
      case 'label': return compact ? 11.5 : 12;
      case 'badge': return compact ? 11 : 12;
      case 'codeBlock': return compact ? 12.5 : 13;
      case 'inlineCode': return compact ? 14 : 15;
      case 'buttonPrimary': return compact ? 15 : 16;
      case 'buttonSecondary': return compact ? 14 : 15;
      case 'metricHero': return compact ? 24 : 26;
      case 'metricCompact': return compact ? 15.5 : 17;
      default: return compact ? 15 : 16;
    }
  }
  static typeMinScale(role: PersonaTypeRole): number {
    switch (role) {
      case 'largeTitle':
      case 'display':
      case 'pageTitle':
      case 'bodyReading':
      case 'inlineCode':
      case 'metricHero':
        return 0.85;
      case 'navTitle':
      case 'cardTitle':
      case 'bodyUi':
      case 'buttonPrimary':
      case 'buttonSecondary':
      case 'metricCompact':
        return 0.88;
      case 'secondary':
      case 'codeBlock':
        return 0.90;
      case 'sectionHeader':
      case 'caption':
        return 0.92;
      case 'label':
        return 0.96;
      case 'badge':
        return 1.00;
      default:
        return 0.88;
    }
  }
  static typeMaxScale(role: PersonaTypeRole): number {
    switch (role) {
      case 'largeTitle': return 1.18;
      case 'display':
      case 'badge':
      case 'metricHero':
        return 1.22;
      case 'navTitle': return 1.25;
      case 'pageTitle': return 1.27;
      case 'label':
      case 'buttonPrimary':
      case 'buttonSecondary':
        return 1.28;
      case 'metricCompact': return 1.30;
      case 'sectionHeader': return 1.32;
      case 'cardTitle':
      case 'bodyUi':
      case 'secondary':
      case 'caption':
      case 'codeBlock':
        return 1.35;
      case 'bodyReading':
      case 'inlineCode':
        return 3.00;
      default:
        return 1.35;
    }
  }
  static typeLineHeightRatio(role: PersonaTypeRole): number {
    switch (role) {
      case 'largeTitle': return 1.18;
      case 'display':
      case 'metricHero':
        return 1.22;
      case 'navTitle':
      case 'badge':
      case 'buttonPrimary':
      case 'buttonSecondary':
      case 'metricCompact':
        return 1.25;
      case 'pageTitle': return 1.26;
      case 'label': return 1.30;
      case 'cardTitle': return 1.32;
      case 'sectionHeader': return 1.35;
      case 'caption': return 1.36;
      case 'bodyUi':
      case 'secondary':
        return 1.42;
      case 'codeBlock':
      case 'inlineCode':
        return 1.44;
      case 'bodyReading': return 1.48;
      default: return 1.42;
    }
  }
  static effectiveFontVp(role: PersonaTypeRole, fontScale: number, compact: boolean = false): number {
    const base = Tokens.typeSize(role, compact);
    const minScale = Tokens.typeMinScale(role);
    const maxScale = Tokens.typeMaxScale(role);
    const scale = Number.isFinite(fontScale) && fontScale > 0 ? fontScale : 1;
    return base * Math.max(minScale, Math.min(maxScale, scale));
  }
  static cappedFontVp(role: PersonaTypeRole, fontScale: number, compact: boolean = false): string {
    return String(Math.round(Tokens.effectiveFontVp(role, fontScale, compact) * 10) / 10) + 'vp';
  }
  static typeLineHeightVp(role: PersonaTypeRole, fontScale: number, compact: boolean = false): string {
    return String(Math.round(Tokens.effectiveFontVp(role, fontScale, compact) * Tokens.typeLineHeightRatio(role) * 10) / 10) + 'vp';
  }
  static typeMinScaleFor(points: number): number {
    return points <= 12 ? 0.96 : points <= 13 ? 0.92 : points <= 15 ? 0.90 : points <= 17 ? 0.88 : 0.85;
  }
  static readonly decisionFraction: number = 0.5;
  static readonly composerGutter: number = 2;
  static readonly composerActionDisc: number = 34;
  static readonly composerMinColumns: number = 5;
  static readonly composerNarrowActions: number = 260;
  static readonly divider: number = 0.5;
  static readonly card: number = 20;
  static readonly header: number = 56;
  static readonly compactStatusInset: number = 62;
  static readonly chrome: number = 40;
  static readonly symbol: number = 22;
  static readonly symbolFont: string = String(Tokens.symbol) + 'vp';
  // Persona caps interface text at iOS xxxLarge. UIKit adds six points to its
  // standard interface styles there. Message, document and editor text retain
  // the full accessibility scale.
  static readonly interfaceFontMaxScale: number = 23 / 17;
  static readonly chromeFontMaxScale: number = 40 / 34;
  static interfaceScaleFor(points: number): number {
    const standard = Math.max(11, Math.min(34, points));
    return (standard + 6) / standard;
  }
  // Native text-field placeholders and menu item content accept lengths in vp.
  static interfaceFontVp(points:number,systemScale:number):string {
    return String(points*Math.min(systemScale,Tokens.interfaceScaleFor(points)))+'vp';
  }
  static readonly avatar: number = 40;
  /** The state mark on an Agent's avatar corner, its ring in the page colour, and Needs you's breath. */
  static readonly stateMark: number = 10;
  static readonly stateMarkRing: number = 2;
  static readonly breath: number = 1100;
  static readonly breathFloor: number = 0.35;
  /** A muted Agent row stays readable but steps back. */
  static readonly mutedOpacity: number = 0.6;
  static readonly avatarChoice: number = 56;
  static readonly caption: number = 13;
  static readonly readingMax: number = 680;
  static readonly footer: number = 4;
  static readonly capsule: number = 24;
  static readonly bubble: number = 20;
  static readonly lineHeight: number = 24;
  static readonly inputLines: number = 144;
  static readonly compactPane: number = 340;
  static readonly popupWidth: number = 280;
  // Compact system-like navigation shares a line with back and menu buttons at every text size.
  static readonly navigationTextMaxScale: number = Tokens.interfaceFontMaxScale;
  static readonly headerSegment: number = 192;
  static readonly headerWideSegment: number = 176;
  static readonly minimumInput: number = 136;
  static readonly hairline: number = 1;
  static readonly fine: number = 4;
  static readonly gap: number = 8;
  static readonly inset: number = 12;
  static readonly page: number = 16;
  static readonly section: number = 24;
  static readonly body: number = 17;
  static readonly meta: number = 14;
  static readonly userBody: number = 16;
  static readonly progressBody: number = 15;
  static readonly replyParagraphGap: number = 12;
  static readonly toolLabel: number = 13;
  static readonly toolMeta: number = 12;
  // A tool's name or title heading its detail sheet.
  static readonly toolDetailTitle: number = 21;
  static readonly toolLeading: string = '18fp';
  static readonly title: number = 20;
  static readonly signInNumber: number = 64;
  static readonly replyHeading1: number = 26;
  static readonly replyHeading2: number = 22;
  static readonly replyHeading4: number = 18;
  static readonly replyBodyLeading: number = 1.45;
  static readonly replyHeadingLeading: number = 1.3;
  static readonly inlineCodeScale: number = 0.9;
  static readonly codeLeading: string = '20fp';
  // iOS Theme.Font / Theme.Radius / Theme.Space canonical scales
  static readonly typeDisplay: number = 28;
  static readonly typeTitle: number = 22;
  static readonly typeHeading: number = 17;
  static readonly typeBody: number = 17;
  static readonly typeSecondary: number = 15;
  static readonly typeCaption: number = 13;
  static readonly typeSectionHeader: number = 13;
  static readonly typeLabel: number = 12;
  static readonly typeCode: number = 13;
  static readonly lineHeightDisplay: number = 34;
  static readonly lineHeightTitle: number = 28;
  static readonly lineHeightHeading: number = 22;
  static readonly lineHeightBody: number = 24;
  static readonly lineHeightSecondary: number = 21;
  static readonly lineHeightCaption: number = 18;
  static readonly lineHeightLabel: number = 16;
  static readonly radiusBadge: number = 6;
  static readonly radiusControl: number = 10;
  static readonly radiusCard: number = 14;
  static readonly radiusSheetCard: number = 20;
  static readonly radiusBubble: number = 20;
  static readonly radiusPanel: number = 22;
  static readonly radiusCapsule: number = 999;
  static readonly spaceXxs: number = 2;
  static readonly spaceXs: number = 4;
  static readonly spaceSm: number = 6;
  static readonly spaceS: number = 8;
  static readonly spaceM: number = 12;
  static readonly spaceL: number = 16;
  static readonly spaceXl: number = 24;
  static readonly controlCompact: number = 36;
  static readonly controlBar: number = 44;
  static readonly controlTouch: number = 48;
  static readonly markdownHeading1: number = 32;
  static readonly markdownHeading2: number = 28;
  static readonly markdownHeading3: number = 24;
  static readonly markdownHeading4: number = 20;
  static readonly markdownHeading5: number = 20;
  static readonly readerPartial: string = '60%';
  static readonly readerFull: Dimension = '100%';
  static readonly touch: number = 48;
  static readonly headerPeerIcons: number = Tokens.touch * 2 + Tokens.gap;
  // A picture a tool call brought back, at the end of its row and the group line: within a one-line row's height.
  static readonly toolThumbnailWidth: number = 40;
  static readonly toolThumbnailHeight: number = 26;
  static readonly qr: number = 240;
  static readonly attachmentPreview: number = 80;
  static readonly attachmentItem: number = 112;
  static readonly attachmentSingleWidth: number = 120;
  static readonly attachmentSingleHeight: number = 96;
  static readonly input: number = 56;
  static readonly inputExpanded: number = 160;
  static readonly tabHeight: number = 56;
  static readonly tabMargin: number = 12;
  static readonly listTail: number = Tokens.footer;
  static readonly master: number = 320;
  static readonly masterMin: number = 280;
  static readonly masterMax: number = 440;
  static readonly collapsed: number = 64;
  static readonly detailMin: number = 320;
  static readonly codeLimit: number = 200000;
  static readonly maxMessage: number = 100000;
}
