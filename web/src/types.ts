export interface Reactions {
  helpfulCount: number;
  daily?: Record<string, string>;
}

export interface Attachment {
  id: number;
  filename: string;
  filesize: number;
  contentType: string;
  description?: string;
  author?: string;
  createdOn?: string;
  proxyUrl: string;
  isPdf: boolean;
  isImage: boolean;
  isZip: boolean;
}

export interface Journal {
  id: number;
  author: string;
  notes: string;
  createdOn: string;
}

export interface SECIBadge {
  code: 'E' | 'R' | 'C' | 'G' | 'T' | 'S';
  label: string;
  condition: string;
  count: number;
  level: number;
  bestLevel: number;
  prevTarget: number;
  nextTarget: number;
}

export interface RecentLevelUp {
  author: string;
  code: 'E' | 'R' | 'C' | 'G' | 'T' | 'S';
  label: string;
  level: number;
}

export interface MonthlyTrend {
  month: string;
  label: string;
  created: number;
  comments: number;
  activities: number;
  activeUsers: number;
  freshRatePct: number;
  resolvedSos: number;
  views: number;
  helpful: number;
}

export interface PeriodAvg {
  months: number;
  avgActivities: number;
  avgActiveUsers: number;
  avgResolvedSos: number;
}

export interface BeforeAfterStats {
  launchMonth: string;
  before: PeriodAvg;
  after: PeriodAvg;
}

export interface DashboardData {
  seasonLabel: string;
  statsSince?: string;
  activeUsers30d: number;
  freshRatePct: number;
  monthlyFlow30d: number;
  views30d: number;
  totalViews: number;
  helpful30d: number;
  totalHelpful: number;
  totalSos: number;
  resolvedSos: number;
  openSos: number;
  monthlyTrends: MonthlyTrend[];
  beforeAfter?: BeforeAfterStats;
  myBadges: SECIBadge[];
  recentLevelUps: RecentLevelUp[];
}

export interface TicketRelation {
  issueId: number;
  relationType: string;
  inHub: boolean;
  subject?: string;
  emoji?: string;
  redmineUrl?: string;
}

export interface Article {
  id: number;
  projectId: string;
  projectLabel: string;
  projectBadge?: string;
  isRoutine: boolean;
  subject: string;
  description: string;
  excerpt: string;
  kbType: string;
  emoji: string;
  author: string;
  authorKey: string;
  assignedTo?: string;
  statusName: string;
  statusKind: 'published' | 'draft' | 'resolved' | 'archived';
  archived: boolean;
  parentId?: number;
  childIds?: number[];
  manualSummaryIds?: number[];
  isSummary: boolean;
  summarySource?: string;
  reactions: Reactions;
  helpfulCount: number;
  uniqueHelpful: number;
  recentHelpful30d?: number;
  viewCount: number;
  isStaleByAge: boolean;
  attachments?: Attachment[];
  attachmentCount: number;
  hasPdf: boolean;
  hasSkillZip: boolean;
  journals?: Journal[];
  relations?: TicketRelation[];
  commentCount: number;
  createdOn: string;
  updatedOn: string;
  lockVersion: number;
  redmineUrl: string;
}

export interface SummaryNavItem {
  id: number;
  subject: string;
  emoji: string;
  kbType: string;
  projectBadge?: string;
  archived: boolean;
}

export interface SummaryContext {
  summaryId: number;
  summaryTitle: string;
  summaryEmoji: string;
  index: number;
  total: number;
  prev?: SummaryNavItem;
  next?: SummaryNavItem;
  steps?: SummaryNavItem[];
}

export interface ArticleDetail {
  article: Article;
  summaryChildren?: SummaryNavItem[];
  parentContexts?: SummaryContext[];
}

export interface Spotlight {
  recentlyUsed: Article[];
  recentlyRefreshed: Article[];
  openSos: Article[];
  mostViewed: Article[];
}

export interface SkillEntry {
  id: string;
  name: string;
  description: string;
  downloadUrl: string;
  source: 'builtin' | 'article';
  articleId?: number;
  filename: string;
  filesize?: number;
}

export interface SimilarCandidate {
  id: number;
  projectId: string;
  projectBadge?: string;
  kbType: string;
  emoji: string;
  subject: string;
  excerpt: string;
  score: number;
  reasons: string[];
  redmineUrl: string;
}

export interface CopilotPublicInfo {
  deepLinkBase: string;
  searchAgent?: string;
  submitAgent?: string;
  decisionModel: string;
}

export interface BoardConfigInfo {
  title: string;
  subtitle: string;
  demoMode: boolean;
  redmineBaseUrl: string;
  publicUrl: string;
  staleDays: number;
  textFormatting?: 'markdown' | 'textile';
  articleMacroMap: Record<string, string>;
  copilot: CopilotPublicInfo;
}

export interface ProjectSummary {
  id: string;
  label: string;
  badge?: string;
  defaultKbType: string;
  isRoutine: boolean;
  count: number;
}

export interface BoardData {
  generatedAt: string;
  today: string;
  currentUser: string;
  currentUserKey?: string;
  favorites: number[];
  config: BoardConfigInfo;
  projects: ProjectSummary[];
  articles: Article[];
  spotlight: Spotlight;
  dashboard: DashboardData;
  skills: SkillEntry[];
  articleMap: Record<number, SummaryNavItem>;
}
