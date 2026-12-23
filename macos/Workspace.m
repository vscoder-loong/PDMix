#import "Workspace.h"
#import "Diagram.h"
#import "Editors.h"

static NSString * const SSOpen = @"open";
static NSString * const SSNewTable = @"newTable";
static NSString * const SSNewReference = @"newReference";
static NSString * const SSLayout = @"layout";
static NSString * const SSCheck = @"check";
static NSString * const SSSQL = @"sql";
static NSString * const SSZoom = @"zoom";

static NSDictionary<NSString *, NSString *> *SSPhysicalCollections(void) {
    return @{@"view":@"views", @"domain":@"domains", @"package":@"packages", @"diagram":@"diagrams", @"advancedObject":@"physicalObjects"};
}
static NSDictionary<NSString *, NSString *> *SSPhysicalLabels(void) {
    return @{@"table":@"数据表", @"reference":@"外键", @"view":@"视图", @"domain":@"域", @"package":@"包", @"diagram":@"物理图", @"advancedObject":@"高级物理对象"};
}
static NSString *SSObjectIcon(NSString *kind) {
    return @{@"view":@"rectangle.on.rectangle", @"domain":@"tag", @"package":@"folder",
        @"diagram":@"point.3.connected.trianglepath.dotted", @"table":@"tablecells", @"reference":@"link"}[kind] ?: @"circle";
}
static NSString *SSEAMRelationshipName(NSString *kind) {
    return @{@"Impact":@"影响关系", @"Fulfillment":@"目标达成关系", @"RoleAssociation":@"角色关联"}[kind] ?: @"关系";
}
static BOOL SSEAMPlan(NSDictionary *object) {
    return [@[@"Program", @"Project", @"Initiative", @"Phase"] containsObject:SSString(object, @"class")];
}
static BOOL SSEAMRolePlayer(NSDictionary *object) {
    return [@[@"Person", @"OrganizationUnit", @"Role"] containsObject:SSString(object, @"class")];
}
static BOOL SSEAMAsset(NSDictionary *object) {
    NSString *kind = SSString(object, @"class");
    return kind.length && ![kind hasSuffix:@"Diagram"] && !SSEAMPlan(object) &&
        ![@[@"Model", @"Package", @"Phase", @"Goal", @"Impact", @"Fulfillment", @"RoleAssociation"] containsObject:kind] &&
        !SSEAMRolePlayer(object);
}
static NSString *SSPackagePath(NSDictionary *model, NSString *identifier) {
    NSMutableArray *parts = [NSMutableArray array];
    NSArray *packages = SSArray(model, @"packages");
    for (NSUInteger depth = 0; identifier.length && depth < 24; depth++) {
        NSDictionary *p = SSRow(packages, identifier);
        if (!p) break;
        [parts insertObject:SSString(p, @"name") atIndex:0];
        identifier = SSString(p, @"parentID");
    }
    return [parts componentsJoinedByString:@" / "];
}

@interface SSFlippedView : NSView @end
@implementation SSFlippedView
- (BOOL)isFlipped { return YES; }
@end

@interface SSBackgroundView : NSView
@property (copy) NSColor *fillColor;
@end
@implementation SSBackgroundView
- (void)drawRect:(NSRect)dirty {
    [self.fillColor setFill];
    NSRectFill(dirty);
}
- (void)viewDidChangeEffectiveAppearance {
    [super viewDidChangeEffectiveAppearance];
    self.needsDisplay = YES;
}
@end

@interface SSWorkspace () <NSToolbarDelegate,NSTableViewDelegate,NSTableViewDataSource,NSSearchFieldDelegate,SSDiagramDelegate>
@property (nonatomic, weak) SSDocument *document;
@property (copy) NSString *selectedTable;
@property (copy) NSString *selectedReference;
@property (copy) NSString *activeDiagramID;
@property (copy) NSString *selectedKind;
@property NSTextField *emptyTitle;
@property NSTextField *emptyHint;
@property NSButton *emptyAdd;
@property NSArray *graphDiagrams;
@property NSSearchField *search;
@property NSTableView *navigator;
@property NSArray<NSDictionary *> *rows;
@property NSTextField *modelName;
@property NSTextField *modelDialect;
@property NSTextField *modelCounts;
@property NSTextField *canvasName;
@property NSTextField *zoomLabel;
@property NSView *emptyView;
@property NSScrollView *canvasScroll;
@property SSDiagram *diagram;
@property NSView *inspectorView;
@property SSFlippedView *inspectorDocument;
@property NSStackView *inspectorStack;
@property BOOL choosingRow;
@property BOOL didFit;
@property BOOL viewingColumns;
@property BOOL showingWarnings;
@end

@implementation SSWorkspace

- (instancetype)initWithDocument:(SSDocument *)document {
    self = [super initWithNibName:nil bundle:nil];
    if (self) {
        _document = document;
        _selectedTable = @"";
        _selectedReference = @"";
        _activeDiagramID = @"";
        _selectedKind = @"";
        _rows = @[];
        _viewingColumns = YES;
        [[NSNotificationCenter defaultCenter] addObserver:self selector:@selector(modelChanged:)
            name:SSModelChanged object:document];
    }
    return self;
}

- (void)viewDidLoad {
    [super viewDidLoad];
    self.splitView.vertical = YES;
    self.splitView.dividerStyle = NSSplitViewDividerStyleThin;

    NSSplitViewItem *sidebar = [NSSplitViewItem sidebarWithViewController:[self createSidebar]];
    sidebar.minimumThickness = 198;
    sidebar.maximumThickness = 328;
    sidebar.preferredThicknessFraction = .175;
    sidebar.canCollapse = YES;
    NSSplitViewItem *center = [NSSplitViewItem splitViewItemWithViewController:[self createCenter]];
    center.minimumThickness = 400;
    center.holdingPriority = NSLayoutPriorityDefaultLow;
    NSSplitViewItem *inspector = [NSSplitViewItem inspectorWithViewController:[self createInspector]];
    inspector.minimumThickness = 260;
    inspector.maximumThickness = 390;
    inspector.preferredThicknessFraction = .22;
    inspector.canCollapse = YES;
    [self addSplitViewItem:sidebar];
    [self addSplitViewItem:center];
    [self addSplitViewItem:inspector];
    [self modelChanged:nil];
}

- (void)viewDidAppear {
    [super viewDidAppear];
    NSWindow *window = self.view.window;
    if (!window.toolbar) {
        NSToolbar *toolbar = [[NSToolbar alloc] initWithIdentifier:@"PDMix.Workspace"];
        toolbar.delegate = self;
        toolbar.displayMode = NSToolbarDisplayModeIconOnly;
        toolbar.allowsUserCustomization = YES;
        toolbar.autosavesConfiguration = YES;
        window.toolbar = toolbar;
        window.toolbarStyle = NSWindowToolbarStyleUnified;
    }
    if (!self.didFit) {
        self.didFit = YES;
        dispatch_async(dispatch_get_main_queue(), ^{
            [self.view layoutSubtreeIfNeeded];
            [self zoomFit:nil];
        });
    }
}

- (NSArray *)toolbarAllowedItemIdentifiers:(NSToolbar *)toolbar { return [self toolbarDefaultItemIdentifiers:toolbar]; }
- (NSArray *)toolbarDefaultItemIdentifiers:(NSToolbar *)toolbar {
    return @[NSToolbarToggleSidebarItemIdentifier, NSToolbarSidebarTrackingSeparatorItemIdentifier,
             SSOpen, SSNewTable, SSNewReference, SSLayout, NSToolbarFlexibleSpaceItemIdentifier,
             SSZoom, SSCheck, SSSQL, NSToolbarInspectorTrackingSeparatorItemIdentifier, NSToolbarToggleInspectorItemIdentifier];
}

- (NSToolbarItem *)toolbar:(NSToolbar *)toolbar itemForItemIdentifier:(NSString *)identifier willBeInsertedIntoToolbar:(BOOL)willInsert {
    NSDictionary *items = @{
        SSOpen:@[@"打开模型…", @"folder", NSStringFromSelector(@selector(openDocument:))],
        SSNewTable:@[@"新建表", @"tablecells.badge.plus", NSStringFromSelector(@selector(newTable:))],
        SSNewReference:@[@"新建外键", @"link.badge.plus", NSStringFromSelector(@selector(newReference:))],
        SSLayout:@[@"自动布局", @"rectangle.3.group", NSStringFromSelector(@selector(layoutTables:))],
        SSCheck:@[@"检查模型", @"checkmark.shield", NSStringFromSelector(@selector(checkModel:))],
        SSSQL:@[@"生成 SQL", @"chevron.left.forwardslash.chevron.right", NSStringFromSelector(@selector(exportSQL:))],
    };
    if ([identifier isEqualToString:SSZoom]) {
        NSArray *labels = @[@"缩小", @"适合窗口", @"放大"];
        NSToolbarItemGroup *group = [NSToolbarItemGroup groupWithItemIdentifier:identifier
            images:@[SSSymbol(@"minus.magnifyingglass",labels[0]), SSSymbol(@"arrow.up.left.and.arrow.down.right",labels[1]),
                     SSSymbol(@"plus.magnifyingglass",labels[2])]
            selectionMode:NSToolbarItemGroupSelectionModeMomentary labels:labels
            target:self action:@selector(zoomGroup:)];
        group.label = @"画布缩放";
        group.paletteLabel = group.label;
        group.bordered = YES;
        return group;
    }
    NSArray *info = items[identifier];
    if (!info) return nil;
    NSToolbarItem *item = [[NSToolbarItem alloc] initWithItemIdentifier:identifier];
    item.label = item.paletteLabel = item.toolTip = info[0];
    item.image = SSSymbol(info[1], info[0]) ?: SSSymbol(@"plus", info[0]);
    item.bordered = YES;
    item.target = [identifier isEqualToString:SSOpen] ? (id)NSApp.delegate : self;
    item.action = NSSelectorFromString(info[2]);
    return item;
}

- (void)zoomGroup:(NSToolbarItemGroup *)sender {
    if (sender.selectedIndex == 0) [self zoomOut:sender];
    else if (sender.selectedIndex == 2) [self zoomIn:sender];
    else [self zoomFit:sender];
}

- (NSViewController *)createSidebar {
    NSViewController *controller = [[NSViewController alloc] initWithNibName:nil bundle:nil];
    NSView *root = [[NSView alloc] initWithFrame:NSMakeRect(0,0,228,700)];
    controller.view = root;
    NSImageView *icon = [NSImageView imageViewWithImage:SSSymbol(@"square.stack.3d.up.fill", @"模型")];
    icon.contentTintColor = SSIndigo();
    icon.symbolConfiguration = [NSImageSymbolConfiguration configurationWithPointSize:22 weight:NSFontWeightMedium];
    [icon.widthAnchor constraintEqualToConstant:36].active = YES;
    [icon.heightAnchor constraintEqualToConstant:38].active = YES;
    self.modelName = SSLabelField(@"", 16, NSFontWeightSemibold, NSColor.labelColor);
    self.modelDialect = SSLabelField(@"", 11, NSFontWeightMedium, NSColor.secondaryLabelColor);
    NSStackView *project = SSStack(@[icon, SSStack(@[self.modelName, self.modelDialect], NSUserInterfaceLayoutOrientationVertical, 2)],
                                   NSUserInterfaceLayoutOrientationHorizontal, 7);
    self.search = [[NSSearchField alloc] init];
    self.search.placeholderString = @"搜索模型对象";
    self.search.delegate = self;
    [self.search setAccessibilityLabel:@"搜索模型对象"];
    self.search.sendsWholeSearchString = NO;
    self.search.sendsSearchStringImmediately = YES;
    self.search.target = self;
    self.search.action = @selector(filterObjects:);

    self.navigator = [[NSTableView alloc] init];
    self.navigator.style = NSTableViewStyleSourceList;
    self.navigator.focusRingType = NSFocusRingTypeNone;
    self.navigator.headerView = nil;
    self.navigator.allowsEmptySelection = YES;
    self.navigator.target = self;
    self.navigator.doubleAction = @selector(editSelected:);
    self.navigator.delegate = self;
    self.navigator.dataSource = self;
    [self.navigator setAccessibilityLabel:@"模型对象"];
    [self.navigator addTableColumn:[[NSTableColumn alloc] initWithIdentifier:@"object"]];
    self.navigator.columnAutoresizingStyle = NSTableViewUniformColumnAutoresizingStyle;
    NSScrollView *scroll = SSScroll(self.navigator, NO);
    for (NSView *v in @[project, self.search, scroll]) {
        v.translatesAutoresizingMaskIntoConstraints = NO;
        [root addSubview:v];
    }
    [NSLayoutConstraint activateConstraints:@[
        [project.topAnchor constraintEqualToAnchor:root.safeAreaLayoutGuide.topAnchor constant:17],
        [project.leadingAnchor constraintEqualToAnchor:root.leadingAnchor constant:12],
        [project.trailingAnchor constraintLessThanOrEqualToAnchor:root.trailingAnchor constant:-12],
        [self.search.topAnchor constraintEqualToAnchor:project.bottomAnchor constant:16],
        [self.search.leadingAnchor constraintEqualToAnchor:root.leadingAnchor constant:12],
        [self.search.trailingAnchor constraintEqualToAnchor:root.trailingAnchor constant:-12],
        [scroll.topAnchor constraintEqualToAnchor:self.search.bottomAnchor constant:10],
        [scroll.leadingAnchor constraintEqualToAnchor:root.leadingAnchor],
        [scroll.trailingAnchor constraintEqualToAnchor:root.trailingAnchor],
        [scroll.bottomAnchor constraintEqualToAnchor:root.bottomAnchor constant:-10],
    ]];
    return controller;
}

- (NSViewController *)createCenter {
    NSViewController *controller = [[NSViewController alloc] initWithNibName:nil bundle:nil];
    NSView *root = [[NSView alloc] initWithFrame:NSMakeRect(0,0,790,700)];
    root.wantsLayer = YES;
    controller.view = root;

    self.diagram = [[SSDiagram alloc] initWithFrame:NSMakeRect(0,0,790,700)];
    self.diagram.delegate = self;
    self.canvasScroll = SSScroll(self.diagram, YES);
    self.canvasScroll.contentView.postsFrameChangedNotifications = YES;
    [[NSNotificationCenter defaultCenter] addObserver:self selector:@selector(canvasResized:)
        name:NSViewFrameDidChangeNotification object:self.canvasScroll.contentView];

    NSImageView *emptyIcon = [NSImageView imageViewWithImage:SSSymbol(@"tablecells", @"数据表")];
    emptyIcon.symbolConfiguration = [NSImageSymbolConfiguration configurationWithPointSize:34 weight:NSFontWeightLight];
    emptyIcon.contentTintColor = SSIndigo();
    self.emptyTitle = SSLabelField(@"创建你的第一张表", 21, NSFontWeightSemibold, NSColor.labelColor);
    self.emptyHint = SSLabelField(@"也可以打开 PowerDesigner PDM、SQL 或 SQLite 文件。", 13, NSFontWeightRegular, NSColor.secondaryLabelColor);
    self.emptyAdd = SSButton(@"新建表", @"plus", self, @selector(newTable:));
    NSStackView *emptyActions = SSStack(@[self.emptyAdd,
        SSButton(@"打开…", @"folder", NSApp.delegate, @selector(openDocument:))], NSUserInterfaceLayoutOrientationHorizontal, 9);
    NSStackView *empty = SSStack(@[emptyIcon, self.emptyTitle, self.emptyHint, emptyActions], NSUserInterfaceLayoutOrientationVertical, 11);
    empty.alignment = NSLayoutAttributeCenterX;
    self.emptyView = empty;

    self.canvasName = SSLabelField(@"物理数据模型", 14, NSFontWeightSemibold, NSColor.labelColor);
    NSImageView *diagramIcon = [NSImageView imageViewWithImage:SSSymbol(@"point.3.connected.trianglepath.dotted", @"关系图")];
    diagramIcon.contentTintColor = SSIndigo();
    NSStackView *heading = SSStack(@[diagramIcon, self.canvasName], NSUserInterfaceLayoutOrientationHorizontal, 7);
    NSView *headingGlass = nil;
#if defined(__MAC_26_0) && __MAC_OS_X_VERSION_MAX_ALLOWED >= __MAC_26_0
    if (@available(macOS 26.0, *)) {
        NSGlassEffectView *glass = [[NSGlassEffectView alloc] init];
        glass.cornerRadius = 17;
        glass.contentView = heading;
        headingGlass = glass;
    }
#endif
    if (!headingGlass) {
        NSVisualEffectView *fallback = [[NSVisualEffectView alloc] init];
        fallback.material = NSVisualEffectMaterialPopover;
        fallback.blendingMode = NSVisualEffectBlendingModeWithinWindow;
        fallback.state = NSVisualEffectStateActive;
        fallback.wantsLayer = YES;
        fallback.layer.cornerRadius = 17;
        fallback.layer.masksToBounds = YES;
        heading.translatesAutoresizingMaskIntoConstraints = NO;
        [fallback addSubview:heading];
        headingGlass = fallback;
    }
    headingGlass.translatesAutoresizingMaskIntoConstraints = NO;

    self.modelCounts = SSLabelField(@"", 11, NSFontWeightMedium, NSColor.secondaryLabelColor);
    self.zoomLabel = SSLabelField(@"100%", 11, NSFontWeightMedium, NSColor.secondaryLabelColor);
    self.zoomLabel.font = [NSFont monospacedDigitSystemFontOfSize:11 weight:NSFontWeightMedium];
    self.zoomLabel.alignment = NSTextAlignmentRight;
    NSStackView *status = SSStack(@[self.modelCounts, self.zoomLabel], NSUserInterfaceLayoutOrientationHorizontal, 10);
    status.distribution = NSStackViewDistributionEqualSpacing;
    SSBackgroundView *statusBack = [[SSBackgroundView alloc] init];
    statusBack.fillColor = NSColor.windowBackgroundColor;
    statusBack.clipsToBounds = YES;
    status.translatesAutoresizingMaskIntoConstraints = NO;
    [statusBack addSubview:status];
    NSBox *rule = [[NSBox alloc] init];
    rule.boxType = NSBoxSeparator;
    rule.translatesAutoresizingMaskIntoConstraints = NO;
    [statusBack addSubview:rule];
    for (NSView *view in @[self.canvasScroll, empty, headingGlass, statusBack]) {
        view.translatesAutoresizingMaskIntoConstraints = NO;
        [root addSubview:view];
    }
    [NSLayoutConstraint activateConstraints:@[
        [self.canvasScroll.topAnchor constraintEqualToAnchor:root.topAnchor],
        [self.canvasScroll.leadingAnchor constraintEqualToAnchor:root.leadingAnchor],
        [self.canvasScroll.trailingAnchor constraintEqualToAnchor:root.trailingAnchor],
        [self.canvasScroll.bottomAnchor constraintEqualToAnchor:statusBack.topAnchor],
        [headingGlass.leadingAnchor constraintEqualToAnchor:root.leadingAnchor constant:19],
        [headingGlass.topAnchor constraintEqualToAnchor:root.safeAreaLayoutGuide.topAnchor constant:13],
        [headingGlass.widthAnchor constraintEqualToAnchor:heading.widthAnchor constant:24],
        [headingGlass.heightAnchor constraintEqualToConstant:34],
        [heading.centerXAnchor constraintEqualToAnchor:headingGlass.centerXAnchor],
        [heading.centerYAnchor constraintEqualToAnchor:headingGlass.centerYAnchor],
        [empty.centerXAnchor constraintEqualToAnchor:root.centerXAnchor],
        [empty.centerYAnchor constraintEqualToAnchor:root.safeAreaLayoutGuide.centerYAnchor],
        [statusBack.leadingAnchor constraintEqualToAnchor:root.leadingAnchor],
        [statusBack.trailingAnchor constraintEqualToAnchor:root.trailingAnchor],
        [statusBack.bottomAnchor constraintEqualToAnchor:root.bottomAnchor],
        [statusBack.heightAnchor constraintEqualToConstant:31],
        [status.leadingAnchor constraintEqualToAnchor:statusBack.leadingAnchor constant:15],
        [status.trailingAnchor constraintEqualToAnchor:statusBack.trailingAnchor constant:-15],
        [status.centerYAnchor constraintEqualToAnchor:statusBack.centerYAnchor],
        [rule.topAnchor constraintEqualToAnchor:statusBack.topAnchor],
        [rule.leadingAnchor constraintEqualToAnchor:statusBack.leadingAnchor],
        [rule.trailingAnchor constraintEqualToAnchor:statusBack.trailingAnchor],
        [rule.heightAnchor constraintEqualToConstant:1],
    ]];
    return controller;
}

- (NSViewController *)createInspector {
    NSViewController *controller = [[NSViewController alloc] initWithNibName:nil bundle:nil];
    NSView *view = [[NSView alloc] initWithFrame:NSMakeRect(0,0,288,700)];
    controller.view = self.inspectorView = view;
    self.inspectorDocument = [[SSFlippedView alloc] init];
    self.inspectorDocument.translatesAutoresizingMaskIntoConstraints = NO;
    NSScrollView *scroll = SSScroll(self.inspectorDocument, NO);
    scroll.translatesAutoresizingMaskIntoConstraints = NO;
    [view addSubview:scroll];
    [NSLayoutConstraint activateConstraints:@[
        [scroll.leadingAnchor constraintEqualToAnchor:view.leadingAnchor],
        [scroll.trailingAnchor constraintEqualToAnchor:view.trailingAnchor],
        [scroll.topAnchor constraintEqualToAnchor:view.safeAreaLayoutGuide.topAnchor],
        [scroll.bottomAnchor constraintEqualToAnchor:view.bottomAnchor],
        [self.inspectorDocument.widthAnchor constraintEqualToAnchor:scroll.contentView.widthAnchor],
    ]];
    return controller;
}

- (void)canvasResized:(NSNotification *)note { [self.diagram updateGeometry]; }

- (NSDictionary *)activeDiagram {
    return SSRow(SSArray(self.document.model, @"diagrams"), self.activeDiagramID);
}
- (NSDictionary *)activeWarehouseDiagram {
    NSDictionary *object = SSRow(SSArray(self.document.model, @"physicalObjects"), self.activeDiagramID);
    return [object[@"class"] isEqual:@"MultidimensionalDiagram"] ? object : nil;
}

- (NSDictionary *)effectiveColumn:(NSDictionary *)column {
    if ([column[@"domainValuesFixed"] boolValue]) return column;
    NSDictionary *domain = SSRow(SSArray(self.document.model, @"domains"), SSString(column, @"domainID"));
    if (!domain) return column;
    NSMutableDictionary *effective = [column mutableCopy];
    if (!SSString(column, @"type").length) effective[@"type"] = SSString(domain, @"type");
    if (!SSString(column, @"default").length) effective[@"default"] = SSString(domain, @"default");
    if ([domain[@"required"] boolValue]) effective[@"required"] = @YES;
    return effective;
}

- (NSDictionary *)graphObject:(NSString *)identifier {
    return SSRow(SSArray(self.document.model[@"graph"], @"objects"), identifier);
}

- (NSString *)kindForObject:(NSString *)identifier {
    if (!identifier.length) return @"";
    if ([self graphObject:identifier]) return @"graph";
    if (SSRow(SSArray(self.document.model, @"tables"), identifier)) return @"table";
    for (NSString *kind in @[@"view", @"domain", @"package", @"advancedObject"]) {
        if (SSRow(SSArray(self.document.model, SSPhysicalCollections()[kind]), identifier)) return kind;
    }
    return @"";
}

- (NSDictionary *)canvasModel {
    NSDictionary *model = self.document.model ?: @{};
    NSDictionary *diagram = self.activeDiagram;
    NSMutableArray *nodes = [NSMutableArray array];
    NSMutableDictionary *objects = [NSMutableDictionary dictionary];
    for (NSDictionary *table in SSArray(model, @"tables")) {
        NSMutableDictionary *card = [table mutableCopy];
        NSMutableArray *columns = [NSMutableArray array];
        for (NSDictionary *column in SSArray(table, @"columns")) {
            [columns addObject:[self effectiveColumn:column]];
        }
        card[@"columns"] = columns;
        if (!diagram) [nodes addObject:card];
        objects[table[@"id"]] = card;
    }
    CGFloat y = 0;
    for (NSDictionary *node in nodes) y = MAX(y, [node[@"position"][@"y"] doubleValue] + 320);
    NSUInteger ordinal = 0;
    for (NSDictionary *view in SSArray(model, @"views")) {
        NSMutableDictionary *card = [view mutableCopy];
        card[@"cardIcon"] = [view[@"materialized"] boolValue] ? @"square.stack" : SSObjectIcon(@"view");
        if (!diagram) {
            card[@"position"] = @{@"x":@(ordinal * (SSCardWidth + 76)), @"y":@(y)};
            ordinal++;
            [nodes addObject:card];
        }
        objects[view[@"id"]] = card;
    }
    for (NSDictionary *object in SSArray(model, @"physicalObjects")) {
        if ([object[@"class"] isEqual:@"Shortcut"] && [object[@"collection"] isEqual:@"Tables"]) {
            NSDictionary *attributes = object[@"attributes"];
            objects[object[@"id"]] = @{@"id":object[@"id"], @"name":SSGraphName(object),
                @"code":SSString(attributes, @"Code"), @"cardIcon":@"arrow.up.right.square", @"columns":@[]};
        }
    }
    if (diagram) {
        for (NSDictionary *symbol in SSArray(diagram, @"symbols")) {
            NSMutableDictionary *node = [objects[symbol[@"objectID"]] mutableCopy];
            if (!node) continue;
            node[@"position"] = symbol[@"position"];
            [nodes addObject:node];
        }
    }
    NSArray *references = SSArray(model, @"references");
    if (diagram) {
        NSSet *displayed = [NSSet setWithArray:SSArray(diagram, @"referenceIDs")];
        references = [references filteredArrayUsingPredicate:[NSPredicate predicateWithBlock:^BOOL(NSDictionary *ref, NSDictionary *bindings) {
            return [displayed containsObject:ref[@"id"]];
        }]];
    }
    return @{@"tables":nodes, @"references":references};
}

- (void)modelChanged:(NSNotification *)note {
    NSDictionary *model = self.document.model ?: @{};
    NSArray *refs = SSArray(model, @"references");
    NSDictionary *graph = model[@"graph"];
    if (graph) {
        self.modelName.stringValue = SSString(model, @"name");
        self.modelDialect.stringValue = SSModelTypes()[graph[@"kind"]];
        if (![self graphObject:self.selectedTable]) self.selectedKind = self.selectedTable = @"";
        [self refreshCanvas];
        [self reloadNavigator];
        [self updateInspector];
        [self.view.window.toolbar validateVisibleItems];
        return;
    }
    if (!self.activeDiagram && !self.activeWarehouseDiagram) self.activeDiagramID = SSString(model, @"defaultDiagramID");
    if (self.selectedTable.length && ![self kindForObject:self.selectedTable].length) {
        self.selectedTable = self.selectedKind = @"";
    }
    if (self.selectedReference.length && !SSRow(refs, self.selectedReference)) self.selectedReference = @"";
    self.modelName.stringValue = SSString(model, @"name");
    NSString *dbms = SSString(model[@"source"], @"target");
    self.modelDialect.stringValue = dbms.length ? dbms : SSDialectName(SSString(model, @"dialect"));
    [self refreshCanvas];
    [self reloadNavigator];
    [self updateInspector];
    [self.view.window.toolbar validateVisibleItems];
}

- (void)refreshCanvas {
    if (self.document.model[@"graph"]) {
        NSDictionary *result = SSRun(@{@"command":@"graphCanvas", @"model":self.document.model, @"id":self.activeDiagramID ?: @""}, nil);
        self.graphDiagrams = SSArray(result, @"diagrams");
        NSString *chosen = SSRow(self.graphDiagrams, self.activeDiagramID) ? self.activeDiagramID : SSString(result, @"defaultDiagram");
        if (![chosen isEqual:self.activeDiagramID]) {
            self.activeDiagramID = chosen;
            result = SSRun(@{@"command":@"graphCanvas", @"model":self.document.model, @"id":chosen}, nil);
        }
        NSDictionary *active = SSRow(self.graphDiagrams, self.activeDiagramID);
        NSString *title = active ? SSGraphName(active) : self.modelDialect.stringValue;
        if ([self.diagram.relationshipTool isEqual:@"Inheritance"]) {
            title = @"从子实体拖到父实体或继承符号，按 Esc 退出";
        } else if (self.diagram.relationshipTool.length) {
            title = [NSString stringWithFormat:@"%@ · 选择起点，再选择终点，按 Esc 取消",
                SSEAMRelationshipName(self.diagram.relationshipTool)];
        }
        self.canvasName.stringValue = title;
        self.diagram.model = result[@"canvas"] ?: @{};
        NSUInteger nodes = SSArray(self.diagram.model, @"tables").count;
        self.emptyView.hidden = nodes > 0;
        self.emptyTitle.stringValue = @"这张图还没有对象";
        self.emptyHint.stringValue = @"从模型菜单添加对象。";
        self.emptyAdd.title = @"新建对象";
        self.modelCounts.stringValue = [NSString stringWithFormat:@"%lu 个图形  ·  %lu 个连线", nodes, SSArray(self.diagram.model, @"references").count];
        [self.diagram setAccessibilityLabel:@"模型画布"];
        return;
    }
    NSDictionary *warehouse = self.activeWarehouseDiagram;
    if (warehouse) {
        NSDictionary *result = SSRun(@{@"command":@"warehouseCanvas", @"model":self.document.model, @"id":self.activeDiagramID}, nil);
        NSDictionary *canvas = result[@"canvas"] ?: @{};
        NSMutableArray *cards = [NSMutableArray array];
        for (NSDictionary *card in SSArray(canvas, @"tables")) {
            NSMutableDictionary *node = [card mutableCopy];
            NSDictionary *object = SSRow(SSArray(self.document.model, @"physicalObjects"), card[@"id"]);
            node[@"cardIcon"] = [object[@"class"] isEqual:@"Fact"] ? @"cube" : @"point.3.connected.trianglepath.dotted";
            [cards addObject:node];
        }
        self.canvasName.stringValue = SSGraphName(warehouse);
        self.diagram.model = @{@"tables":cards, @"references":SSArray(canvas, @"references")};
        self.emptyView.hidden = cards.count > 0;
        self.emptyTitle.stringValue = @"多维图还没有对象";
        self.emptyHint.stringValue = @"从物理模型生成事实与维度。";
        self.emptyAdd.hidden = YES;
        self.modelCounts.stringValue = [NSString stringWithFormat:@"%lu 个对象  ·  %lu 个关联", cards.count, SSArray(canvas, @"references").count];
        [self.diagram setAccessibilityLabel:@"多维图画布"];
        return;
    }
    NSDictionary *physical = self.document.model;
    NSArray *tables = SSArray(physical, @"tables"), *views = SSArray(physical, @"views");
    NSUInteger total = 0, refs = SSArray(physical, @"references").count;
    for (NSDictionary *table in tables) total += SSArray(table, @"columns").count;
    self.modelCounts.stringValue = views.count ? [NSString stringWithFormat:@"%lu 张表  ·  %lu 个视图  ·  %lu 个外键", tables.count, views.count, refs] :
        [NSString stringWithFormat:@"%lu 张表  ·  %lu 个字段  ·  %lu 个外键", tables.count, total, refs];
    NSDictionary *diagram = self.activeDiagram;
    self.canvasName.stringValue = diagram ? SSString(diagram, @"name") : SSString(self.document.model, @"diagram");
    self.diagram.model = [self canvasModel];
    self.emptyView.hidden = SSArray(self.diagram.model, @"tables").count > 0;
    self.emptyAdd.hidden = NO;
    self.emptyAdd.title = @"新建表";
    self.emptyTitle.stringValue = (tables.count || views.count) ? @"这张图还没有符号" : @"创建你的第一张表";
    self.emptyHint.stringValue = @"从模型菜单添加数据表或视图。";
    [self.diagram setAccessibilityLabel:@"物理数据模型画布"];
}

- (void)switchDiagram:(NSString *)identifier {
    self.diagram.relationshipTool = @"";
    self.activeDiagramID = identifier;
    [self refreshCanvas];
    [self selectTable:@"" reveal:NO];
    [self zoomFit:nil];
}

- (void)controlTextDidChange:(NSNotification *)notification { [self reloadNavigator]; }
- (void)filterObjects:(id)sender { [self reloadNavigator]; }
- (void)reloadNavigator {
    NSDictionary *model = self.document.model;
    NSString *query = self.search.stringValue;
    NSMutableArray *rows = [NSMutableArray array];
    if (model[@"graph"]) {
        [self reloadGraphNavigator:query];
        return;
    }
    [rows addObject:@{@"kind":@"section", @"title":@"物理图", @"id":@""}];
    NSArray *diagrams = SSArray(model, @"diagrams");
    if (!diagrams.count) {
        [rows addObject:@{@"kind":@"diagram", @"title":SSString(model, @"diagram"), @"id":@""}];
    }
    for (NSDictionary *d in diagrams) {
        [rows addObject:@{@"kind":@"diagram", @"title":SSString(d, @"name"), @"id":d[@"id"],
            @"detail":SSPackagePath(model, SSString(d, @"packageID"))}];
    }
    NSArray *warehouseDiagrams = [SSArray(model, @"physicalObjects") filteredArrayUsingPredicate:
        [NSPredicate predicateWithFormat:@"class == %@", @"MultidimensionalDiagram"]];
    if (warehouseDiagrams.count) [rows addObject:@{@"kind":@"section", @"title":@"多维图", @"id":@""}];
    for (NSDictionary *d in warehouseDiagrams) {
        [rows addObject:@{@"kind":@"diagram", @"id":d[@"id"], @"title":SSGraphName(d)}];
    }
    [rows addObject:@{@"kind":@"section", @"title":@"数据表", @"id":@""}];
    NSArray *tables = [SSArray(model,@"tables") sortedArrayUsingComparator:^NSComparisonResult(NSDictionary *a, NSDictionary *b) {
        return [SSString(a, @"code") localizedStandardCompare:SSString(b, @"code")];
    }];
    for (NSDictionary *table in tables) {
        BOOL match = !query.length || [SSLabel(table) localizedCaseInsensitiveContainsString:query] ||
            [SSString(table,@"name") localizedCaseInsensitiveContainsString:query];
        if (!match) {
            for (NSDictionary *column in SSArray(table,@"columns")) {
                if ([SSString(column,@"name") localizedCaseInsensitiveContainsString:query] ||
                    [SSString(column,@"code") localizedCaseInsensitiveContainsString:query]) { match = YES; break; }
            }
        }
        if (!match) continue;
        NSString *path = SSPackagePath(model, SSString(table, @"packageID"));
        NSString *detail = path.length ? [NSString stringWithFormat:@"%@ · %@", path, SSLabel(table)] : SSLabel(table);
        [rows addObject:@{@"kind":@"table", @"id":table[@"id"], @"title":SSString(table,@"name"), @"detail":detail}];
    }
    NSArray *refs = SSArray(model, @"references");
    if (refs.count) [rows addObject:@{@"kind":@"section", @"title":@"外键", @"id":@""}];
    for (NSDictionary *ref in refs) {
        NSString *code = SSString(ref,@"code");
        NSDictionary *child = SSRow(tables,SSString(ref,@"child")), *parent = SSRow(tables,SSString(ref,@"parent"));
        NSString *detail = [NSString stringWithFormat:@"%@ → %@", SSLabel(child), SSLabel(parent)];
        if (!query.length || [code localizedCaseInsensitiveContainsString:query] ||
            [detail localizedCaseInsensitiveContainsString:query]) {
            [rows addObject:@{@"kind":@"reference", @"id":ref[@"id"], @"title":code, @"detail":detail}];
        }
    }
    for (NSString *kind in @[@"view", @"domain", @"package", @"advancedObject"]) {
        NSArray *objects = SSArray(model, SSPhysicalCollections()[kind]);
        if (!objects.count) continue;
        [rows addObject:@{@"kind":@"section", @"title":SSPhysicalLabels()[kind], @"id":@""}];
        for (NSDictionary *object in objects) {
            BOOL advanced = [kind isEqual:@"advancedObject"];
            if (advanced && ([SSString(object, @"class") hasSuffix:@"Symbol"] || [object[@"class"] isEqual:@"MultidimensionalDiagram"])) continue;
            NSString *name = advanced ? SSGraphName(object) : SSString(object, @"name");
            NSString *code = advanced ? SSString(object[@"attributes"], @"Code") : SSLabel(object);
            if (query.length && ![name localizedCaseInsensitiveContainsString:query] &&
                ![code localizedCaseInsensitiveContainsString:query]) continue;
            NSString *detail = [kind isEqual:@"view"] && [object[@"materialized"] boolValue] ?
                [NSString stringWithFormat:@"%@ · 物化", code] : code;
            if (advanced) detail = [NSString stringWithFormat:@"%@ · %@", SSAdvancedClassLabel(object[@"class"]), code];
            [rows addObject:@{@"kind":kind, @"id":object[@"id"], @"title":name, @"detail":detail}];
        }
    }
    self.rows = rows;
    self.choosingRow = YES;
    [self.navigator reloadData];
    [self syncSelection];
    self.choosingRow = NO;
}
- (void)reloadGraphNavigator:(NSString *)query {
    NSDictionary *graph = self.document.model[@"graph"];
    NSMutableArray *rows = [NSMutableArray arrayWithObject:@{@"kind":@"section", @"id":@"", @"title":@"图与视图"}];
    NSMutableSet *diagramIDs = [NSMutableSet set];
    for (NSDictionary *d in self.graphDiagrams) {
        [diagramIDs addObject:d[@"id"]];
        [rows addObject:@{@"kind":@"diagram", @"id":d[@"id"], @"title":SSGraphName(d)}];
    }
    [rows addObject:@{@"kind":@"section", @"id":@"", @"title":@"模型对象"}];
    NSArray *hidden = @[@"Model", @"Project", @"TargetModel", @"ExtendedModelDefinition", @"PersistentSelectionManager", @"DefaultGroup",
        @"DTDDeclaration", @"DTDAttributeList", @"SchemaExtension"];
    NSArray *objects = SSArray(graph, @"objects");
    for (NSDictionary *object in objects) {
        NSString *idValue = SSString(object, @"id"), *type = SSString(object, @"class");
        if ([diagramIDs containsObject:idValue] || [hidden containsObject:type] ||
            [type hasSuffix:@"Symbol"] || [@[@"Symbols", @"BPMNDetails"] containsObject:object[@"collection"] ?: @""]) continue;
        NSString *name = SSGraphName(object);
        if (query.length && ![name localizedCaseInsensitiveContainsString:query] && ![type localizedCaseInsensitiveContainsString:query] &&
            ![SSString(object[@"attributes"], @"Code") localizedCaseInsensitiveContainsString:query]) continue;
        NSDictionary *parent = SSRow(objects, SSString(object, @"parentID"));
        BOOL nested = parent && ![hidden containsObject:parent[@"class"]];
        NSString *detail = nested ? [NSString stringWithFormat:@"%@ · %@", SSGraphName(parent), type] : type;
        [rows addObject:@{@"kind":@"graph", @"id":idValue, @"title":name, @"detail":detail}];
    }
    self.rows = rows;
    self.choosingRow = YES;
    [self.navigator reloadData];
    [self syncSelection];
    self.choosingRow = NO;
}

- (NSInteger)numberOfRowsInTableView:(NSTableView *)tableView { return self.rows.count; }
- (BOOL)tableView:(NSTableView *)tableView isGroupRow:(NSInteger)row { return [self.rows[row][@"kind"] isEqual:@"section"]; }
- (BOOL)tableView:(NSTableView *)tableView shouldSelectRow:(NSInteger)row { return ![self tableView:tableView isGroupRow:row]; }
- (CGFloat)tableView:(NSTableView *)tableView heightOfRow:(NSInteger)row {
    NSString *kind = self.rows[row][@"kind"];
    return [kind isEqual:@"section"] ? 26 : ([kind isEqual:@"diagram"] ? 32 : 39);
}
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSDictionary *entry = self.rows[row];
    NSString *kind = entry[@"kind"];
    NSTableCellView *cell = [[NSTableCellView alloc] init];
    BOOL group = [kind isEqual:@"section"];
    NSTextField *title = SSLabelField(entry[@"title"], group ? 11 : 12,
        group ? NSFontWeightSemibold : NSFontWeightMedium, group ? NSColor.secondaryLabelColor : NSColor.labelColor);
    cell.textField = title;
    [cell setAccessibilityLabel:entry[@"title"]];
    NSView *content = title;
    if (!group) {
        NSString *symbol = SSObjectIcon(kind);
        NSImageView *icon = [NSImageView imageViewWithImage:SSSymbol(symbol, entry[@"title"])];
        icon.contentTintColor = [kind isEqual:@"reference"] ? NSColor.secondaryLabelColor : SSIndigo();
        icon.symbolConfiguration = [NSImageSymbolConfiguration configurationWithPointSize:13 weight:NSFontWeightMedium];
        [icon.widthAnchor constraintEqualToConstant:19].active = YES;
        NSArray *lines = @[title];
        NSString *detail = SSString(entry, @"detail");
        if (detail.length && ![title.stringValue isEqualToString:detail]) {
            NSTextField *second = SSLabelField(detail, 10, NSFontWeightRegular, NSColor.secondaryLabelColor);
            lines = @[title, second];
        }
        content = SSStack(@[icon, SSStack(lines, NSUserInterfaceLayoutOrientationVertical, 1)], NSUserInterfaceLayoutOrientationHorizontal, 7);
    }
    content.translatesAutoresizingMaskIntoConstraints = NO;
    [cell addSubview:content];
    [NSLayoutConstraint activateConstraints:@[
        [content.leadingAnchor constraintEqualToAnchor:cell.leadingAnchor constant:group ? 11 : 8],
        [content.trailingAnchor constraintLessThanOrEqualToAnchor:cell.trailingAnchor constant:-6],
        [content.centerYAnchor constraintEqualToAnchor:cell.centerYAnchor],
    ]];
    return cell;
}

- (void)tableViewSelectionDidChange:(NSNotification *)note {
    if (self.choosingRow) return;
    NSInteger row = self.navigator.selectedRow;
    if (row < 0) return;
    NSDictionary *value = self.rows[row];
    if ([value[@"kind"] isEqual:@"reference"]) [self selectReference:value[@"id"]];
    else if ([value[@"kind"] isEqual:@"diagram"]) [self switchDiagram:value[@"id"]];
    else [self selectTable:value[@"id"] reveal:YES];
}

- (void)syncSelection {
    BOOL old = self.choosingRow;
    self.choosingRow = YES;
    NSUInteger row = [self.rows indexOfObjectPassingTest:^BOOL(NSDictionary *item, NSUInteger i, BOOL *stop) {
        NSString *wanted = self.selectedReference.length ? self.selectedReference : self.selectedTable;
        return wanted.length ? [item[@"id"] isEqual:wanted] : ([item[@"kind"] isEqual:@"diagram"] && [item[@"id"] isEqual:self.activeDiagramID]);
    }];
    if (row != NSNotFound) [self.navigator selectRowIndexes:[NSIndexSet indexSetWithIndex:row] byExtendingSelection:NO];
    else [self.navigator deselectAll:nil];
    self.choosingRow = old;
}

- (void)selectTable:(NSString *)identifier reveal:(BOOL)reveal {
    BOOL changed = ![self.selectedTable isEqualToString:identifier];
    self.selectedTable = identifier ?: @"";
    self.selectedKind = [self kindForObject:identifier];
    if ([self.selectedKind isEqualToString:@"table"]) self.viewingColumns = YES;
    self.selectedReference = @"";
    if (reveal && identifier.length) [self.diagram revealTable:identifier];
    [self syncSelection];
    [self updateInspector];
    if (changed) [self.inspectorDocument scrollPoint:NSZeroPoint];
}
- (void)selectReference:(NSString *)identifier {
    self.selectedTable = self.selectedKind = @"";
    self.selectedReference = identifier ?: @"";
    [self syncSelection];
    [self updateInspector];
}
- (void)diagram:(SSDiagram *)view selectTable:(NSString *)identifier { [self selectTable:identifier reveal:NO]; }
- (void)diagram:(SSDiagram *)view selectReference:(NSString *)identifier {
    if (self.document.model[@"graph"] || self.activeWarehouseDiagram) [self selectTable:identifier reveal:NO];
    else [self selectReference:identifier];
}
- (void)diagram:(SSDiagram *)view moveTable:(NSString *)identifier to:(NSPoint)p {
    [self edit:@{@"operation":@"move", @"id":identifier, @"position":@{@"x":@(p.x), @"y":@(p.y)}} label:@"移动符号"];
}
- (void)diagram:(SSDiagram *)view editTable:(NSString *)identifier {
    [self selectTable:identifier reveal:NO];
    [self editSelected:nil];
}
- (void)diagram:(SSDiagram *)view editReference:(NSString *)identifier {
    if (self.document.model[@"graph"]) [self openGraphObject:identifier];
    else if (self.activeWarehouseDiagram) [self openPhysical:@"advancedObject" identifier:identifier];
    else [self openReference:identifier];
}
- (void)diagram:(SSDiagram *)view magnifyBy:(CGFloat)amount { [self zoomTo:self.diagram.zoom*amount]; }

static NSTextField *InspectorText(NSString *text, CGFloat size, NSColor *color) {
    NSTextField *body = [NSTextField wrappingLabelWithString:text ?: @""];
    body.font = [NSFont systemFontOfSize:size];
    body.textColor = color;
    body.selectable = YES;
    return body;
}
static NSTextField *ColumnInspectorText(NSString *label, NSString *value) {
    NSTextField *field = InspectorText(label.length ? [NSString stringWithFormat:@"%@  %@", label, value] : value,
        11, NSColor.secondaryLabelColor);
    field.lineBreakMode = NSLineBreakByCharWrapping;
    return field;
}
static NSView *InspectorRule(void) {
    NSBox *rule = [[NSBox alloc] init];
    rule.boxType = NSBoxSeparator;
    [rule.heightAnchor constraintEqualToConstant:1].active = YES;
    return rule;
}
static NSView *MetaRow(NSString *label, NSString *value) {
    NSTextField *left = SSLabelField(label, 11, NSFontWeightMedium, NSColor.secondaryLabelColor);
    NSTextField *right = SSLabelField(value, 12, NSFontWeightMedium, NSColor.labelColor);
    right.alignment = NSTextAlignmentRight;
    right.selectable = YES;
    [left setContentCompressionResistancePriority:NSLayoutPriorityRequired forOrientation:NSLayoutConstraintOrientationHorizontal];
    NSStackView *row = SSStack(@[left, right], NSUserInterfaceLayoutOrientationHorizontal, 10);
    row.distribution = NSStackViewDistributionEqualSpacing;
    return row;
}

- (void)updateInspector {
    self.diagram.selectedTable = self.selectedTable;
    self.diagram.selectedReference = self.selectedReference;
    NSDictionary *model = self.document.model;
    NSArray *tables = SSArray(model,@"tables"), *references = SSArray(model,@"references");
    NSDictionary *table = SSRow(tables,self.selectedTable), *reference = SSRow(references,self.selectedReference);
    NSDictionary *other = SSRow(SSArray(model, SSPhysicalCollections()[self.selectedKind] ?: @""), self.selectedTable);
    NSDictionary *graphObject = [self graphObject:self.selectedTable];
    NSMutableArray<NSView *> *views = [NSMutableArray array];
    BOOL advanced = [self.selectedKind isEqual:@"advancedObject"];
    NSString *title = table ? SSString(table,@"name") : reference ? SSString(reference,@"code") : other ? (advanced ? SSGraphName(other) : SSString(other, @"name")) : graphObject ? SSGraphName(graphObject) : SSString(model,@"name");
    NSString *label = table ? @"数据表" : reference ? @"外键" : other ? (advanced ? SSAdvancedClassLabel(other[@"class"]) : SSPhysicalLabels()[self.selectedKind]) : graphObject ? SSString(graphObject, @"class") : self.modelDialect.stringValue;
    NSString *symbol = table ? @"tablecells" : reference ? @"link" : other ? SSObjectIcon(self.selectedKind) : @"square.stack.3d.up";
    NSImageView *icon = [NSImageView imageViewWithImage:SSSymbol(symbol,label)];
    icon.contentTintColor = SSIndigo();
    icon.symbolConfiguration = [NSImageSymbolConfiguration configurationWithPointSize:25 weight:NSFontWeightMedium];
    NSTextField *kind = SSLabelField(label, 11, NSFontWeightSemibold, NSColor.secondaryLabelColor);
    NSTextField *heading = SSLabelField(title, 21, NSFontWeightSemibold, NSColor.labelColor);
    [heading setContentCompressionResistancePriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
    NSButton *edit = SSButton(@"", @"square.and.pencil", self, table || reference || other || graphObject ? @selector(editSelected:) : @selector(modelSettings:));
    edit.toolTip = table ? @"编辑表" : reference ? @"编辑外键" : other || graphObject ? @"编辑对象" : @"模型设置";
    [edit setAccessibilityLabel:edit.toolTip];
    NSStackView *hero = SSStack(@[icon, SSStack(@[kind,heading],NSUserInterfaceLayoutOrientationVertical,2), edit],
        NSUserInterfaceLayoutOrientationHorizontal, 10);
    [views addObject:hero];
    if (table) {
        NSSegmentedControl *tabs = [NSSegmentedControl segmentedControlWithLabels:@[@"概览",@"字段"]
            trackingMode:NSSegmentSwitchTrackingSelectOne target:self action:@selector(changeInspectorTab:)];
        tabs.selectedSegment = self.viewingColumns ? 1 : 0;
        [tabs setAccessibilityLabel:@"数据表检查器"];
        [views addObject:tabs];
        [views addObject:InspectorRule()];
        if (self.viewingColumns) {
            [self addColumnRows:table to:views];
        } else {
            [views addObjectsFromArray:@[MetaRow(@"物理名", SSString(table,@"code")),
                MetaRow(@"所有者", SSString(table,@"owner").length ? SSString(table,@"owner") : @"—"),
                MetaRow(@"字段", [@(SSArray(table,@"columns").count) stringValue]),
                MetaRow(@"主键字段", [@(SSArray(table,@"primaryKey").count) stringValue]),
                MetaRow(@"候选键", [@(SSArray(table,@"keys").count) stringValue]),
                MetaRow(@"索引", [@(SSArray(table,@"indexes").count) stringValue])]];
            NSString *path = SSPackagePath(model, SSString(table, @"packageID"));
            if (path.length) [views addObject:MetaRow(@"包", path)];
            NSString *comment = SSString(table,@"comment");
            if (comment.length) {
                [views addObjectsFromArray:@[InspectorRule(),SSLabelField(@"备注",12,NSFontWeightSemibold,NSColor.labelColor),
                                            InspectorText(comment,12,NSColor.secondaryLabelColor)]];
            }
            NSMutableArray *links = [NSMutableArray array];
            for (NSDictionary *fk in references) {
                if ([fk[@"child"] isEqual:table[@"id"]] || [fk[@"parent"] isEqual:table[@"id"]]) [links addObject:fk];
            }
            if (links.count) {
                [views addObjectsFromArray:@[InspectorRule(),SSLabelField(@"关联外键",12,NSFontWeightSemibold,NSColor.labelColor)]];
                for (NSDictionary *fk in links) {
                    NSButton *button = SSButton(fk[@"code"], @"link", self, @selector(jumpToReference:));
                    button.identifier = fk[@"id"];
                    button.alignment = NSTextAlignmentLeft;
                    button.lineBreakMode = NSLineBreakByTruncatingTail;
                    [views addObject:button];
                }
            }
        }
    } else if (reference) {
        NSDictionary *child = SSRow(tables, reference[@"child"]), *parent = SSRow(tables, reference[@"parent"]);
        [views addObjectsFromArray:@[InspectorRule(), MetaRow(@"源表", SSLabel(child)), MetaRow(@"目标表", SSLabel(parent)),
            MetaRow(@"删除时", SSString(reference,@"onDelete")), MetaRow(@"更新时", SSString(reference,@"onUpdate")),
            InspectorRule(),SSLabelField(@"字段映射",12,NSFontWeightSemibold,NSColor.labelColor)]];
        for (NSDictionary *pair in SSArray(reference, @"pairs")) {
            NSString *a = SSString(SSRow(SSArray(child,@"columns"),pair[@"child"]),@"code");
            NSString *b = SSString(SSRow(SSArray(parent,@"columns"),pair[@"parent"]),@"code");
            [views addObject:InspectorText([NSString stringWithFormat:@"%@ → %@",a,b],12,NSColor.secondaryLabelColor)];
        }
    } else if (graphObject) {
        NSDictionary *attributes = graphObject[@"attributes"];
        [views addObject:InspectorRule()];
        for (NSString *key in @[@"Code", @"DataType", @"Stereotype", @"URL", @"Entity1ToEntity2RoleCardinality", @"Entity2ToEntity1RoleCardinality"]) {
            NSString *value = SSString(attributes, key);
            if (value.length) [views addObject:MetaRow(key, value)];
        }
        if ([model[@"graph"][@"kind"] isEqual:@"xsm"]) {
            for (NSArray *item in @[@[@"TypeName", @"类型"], @[@"ReferenceName", @"引用"], @[@"SchemaLocation", @"模式位置"],
                @[@"DTDContent", @"内容模型"], @[@"XDRDataType", @"数据类型"], @[@"Use", @"使用方式"]]) {
                NSString *value = SSString(attributes, item[0]);
                if (value.length) [views addObject:MetaRow(item[1], value)];
            }
        }
        if ([model[@"graph"][@"kind"] isEqual:@"oom"]) {
            for (NSArray *item in @[@[@"Parameter.DataType", @"参数类型"], @[@"ReturnType", @"返回类型"], @[@"Multiplicity", @"多重性"],
                @[@"RoleAName", @"A 端角色"], @[@"RoleAMultiplicity", @"A 端多重性"],
                @[@"RoleBName", @"B 端角色"], @[@"RoleBMultiplicity", @"B 端多重性"]]) {
                NSString *value = SSString(attributes, item[0]);
                if (value.length) [views addObject:MetaRow(item[1], value)];
            }
        }
        NSString *shapeData = SSString(attributes, @"Visio.Properties");
        if (shapeData.length) {
            id values = [NSJSONSerialization JSONObjectWithData:[shapeData dataUsingEncoding:NSUTF8StringEncoding] options:0 error:nil];
            if ([values isKindOfClass:NSDictionary.class]) {
                for (NSString *key in [[values allKeys] sortedArrayUsingSelector:@selector(localizedStandardCompare:)]) {
                    [views addObject:MetaRow(key, SSString(values, key))];
                }
            }
        }
        if (SSString(attributes, @"Comment").length) [views addObject:InspectorText(SSString(attributes, @"Comment"), 12, NSColor.secondaryLabelColor)];
        if ([graphObject[@"class"] isEqual:@"Entity"] && [model[@"graph"][@"kind"] isEqual:@"ldm"]) {
            NSDictionary *card = SSRow(SSArray(self.diagram.model, @"tables"), self.selectedTable);
            NSMutableArray *inherited = [NSMutableArray array];
            for (NSDictionary *column in SSArray(card, @"columns")) {
                NSString *origin = SSString(column, @"inheritedFrom");
                NSDictionary *source = [self graphObject:origin];
                if (!source) continue;
                NSButton *button = SSButton(SSLabel(column), @"arrow.turn.down.right", self, @selector(jumpToGraphObject:));
                button.identifier = origin;
                NSString *parent = SSGraphName([self graphObject:SSString(source, @"parentID")]);
                button.toolTip = [NSString stringWithFormat:@"来源实体 %@", parent];
                [inherited addObject:button];
            }
            if (inherited.count) {
                [views addObject:InspectorText(@"继承属性", 12, NSColor.secondaryLabelColor)];
                [views addObjectsFromArray:inherited];
            }
        }
        NSDictionary *references = graphObject[@"references"];
        for (NSString *role in [references.allKeys sortedArrayUsingSelector:@selector(compare:)]) {
            for (NSDictionary *link in SSArray(references, role)) {
                NSDictionary *destination = [self graphObject:link[@"id"]];
                if (!destination) continue;
                NSButton *button = SSButton(SSGraphName(destination), @"link", self, @selector(jumpToGraphObject:));
                button.identifier = link[@"id"];
                button.toolTip = role;
                [views addObject:button];
            }
        }
    } else if (model[@"graph"]) {
        [views addObject:MetaRow(@"模型类型", self.modelDialect.stringValue)];
        NSString *target = SSString(model[@"graph"], @"target");
        if (target.length) [views addObject:MetaRow(@"目标", target)];
        NSUInteger warnings = SSArray(model[@"source"], @"warnings").count;
        if (warnings) [views addObject:SSButton([NSString stringWithFormat:@"查看 %lu 条导入说明", warnings],
            @"exclamationmark.circle", self, @selector(checkModel:))];
    } else if (advanced && other) {
        NSDictionary *attributes = other[@"attributes"];
        [views addObjectsFromArray:@[InspectorRule(), MetaRow(@"标识", SSString(attributes, @"Code"))]];
        if ([SSString(other, @"class") isEqual:@"Fact"]) {
            [views addObject:SSButton(@"新建事实度量…", @"plus", self, @selector(newFactMeasure:))];
        }
        for (NSString *key in @[@"DataType", @"AggregateFunction", @"Comment", @"PhysicalOptions", @"SQLDefinition", @"Procedure.Text", @"Trigger.Text"]) {
            NSString *value = SSString(attributes, key);
            if (value.length) [views addObject:InspectorText(value, 12, NSColor.labelColor)];
        }
        for (NSString *role in @[@"SourceTables", @"SourceReference", @"DefaultHierarchy"]) {
            for (NSDictionary *reference in SSArray(other[@"references"], role)) {
                NSDictionary *linked = SSRow(tables, reference[@"id"]) ?: SSRow(SSArray(model, @"views"), reference[@"id"]);
                if (linked) [views addObject:MetaRow(@"来源", SSLabel(linked))];
            }
        }
    } else if (other) {
        [views addObjectsFromArray:@[InspectorRule(), MetaRow(@"标识", SSLabel(other))]];
        if ([self.selectedKind isEqual:@"view"]) {
            [views addObject:MetaRow(@"类型", [other[@"materialized"] boolValue] ? @"物化视图" : @"视图")];
            [views addObject:InspectorText(SSString(other, @"query"), 12, NSColor.labelColor)];
        } else if ([self.selectedKind isEqual:@"domain"]) {
            [views addObject:MetaRow(@"数据类型", SSString(other, @"type"))];
            if (SSString(other, @"default").length) [views addObject:MetaRow(@"默认值", SSString(other, @"default"))];
        }
        if (SSString(other, @"comment").length) [views addObject:InspectorText(SSString(other, @"comment"), 12, NSColor.secondaryLabelColor)];
    } else {
        [views addObjectsFromArray:@[InspectorRule(),MetaRow(@"SQL 方言",SSDialectName(SSString(model,@"dialect"))),
            MetaRow(@"数据表",[@(tables.count) stringValue]), MetaRow(@"外键",[@(references.count) stringValue])]];
        NSDictionary *source = model[@"source"];
        NSString *format = SSString(source,@"format"), *version = SSString(source,@"version");
        if (format.length) {
            [views addObject:InspectorRule()];
            [views addObject:MetaRow(@"导入来源",format)];
            if (version.length) [views addObject:MetaRow(@"版本",version)];
        }
        NSArray *warnings = SSArray(source,@"warnings");
        if (warnings.count) [views addObject:SSButton([NSString stringWithFormat:@"查看 %lu 条导入说明",warnings.count],
            @"exclamationmark.circle", self, @selector(checkModel:))];
    }
    [self.inspectorStack removeFromSuperview];
    self.inspectorStack = SSStack(views, NSUserInterfaceLayoutOrientationVertical, 13);
    self.inspectorStack.translatesAutoresizingMaskIntoConstraints = NO;
    [self.inspectorDocument addSubview:self.inspectorStack];
    [NSLayoutConstraint activateConstraints:@[
        [self.inspectorStack.topAnchor constraintEqualToAnchor:self.inspectorDocument.topAnchor constant:20],
        [self.inspectorStack.leadingAnchor constraintEqualToAnchor:self.inspectorDocument.leadingAnchor constant:15],
        [self.inspectorStack.trailingAnchor constraintEqualToAnchor:self.inspectorDocument.trailingAnchor constant:-15],
        [self.inspectorStack.bottomAnchor constraintEqualToAnchor:self.inspectorDocument.bottomAnchor constant:-20],
    ]];
    for (NSView *view in views) [view.widthAnchor constraintEqualToAnchor:self.inspectorStack.widthAnchor].active = YES;
}

- (void)addColumnRows:(NSDictionary *)table to:(NSMutableArray *)views {
    NSArray *columns = SSArray(table,@"columns");
    if (!columns.count) {
        [views addObject:InspectorText(@"此表没有字段", 12, NSColor.secondaryLabelColor)];
        return;
    }
    NSArray *primary = SSArray(table,@"primaryKey");
    NSSet *primaryIDs = [NSSet setWithArray:primary];
    [views addObject:SSLabelField([NSString stringWithFormat:@"%lu 个字段", columns.count],
        11, NSFontWeightSemibold, NSColor.secondaryLabelColor)];
    NSArray *domains = SSArray(self.document.model, @"domains");
    NSArray *sequences = SSArray(self.document.model, @"physicalObjects");
    for (NSDictionary *col in columns) {
        NSDictionary *effective = [self effectiveColumn:col];
        NSString *code = SSString(col,@"code");
        NSString *name = SSString(col,@"name");
        NSTextField *headline = InspectorText(code, 12, NSColor.labelColor);
        headline.font = [NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightMedium];
        headline.lineBreakMode = NSLineBreakByCharWrapping;
        [headline setAccessibilityLabel:@"字段代码"];
        NSMutableArray<NSView *> *lines = [NSMutableArray arrayWithObject:headline];
        if (name.length && ![name isEqualToString:code]) [lines addObject:ColumnInspectorText(@"名称", name)];
        NSString *type = SSString(effective,@"type");
        [lines addObject:ColumnInspectorText(@"数据类型", type.length ? type : @"—")];

        NSMutableArray<NSString *> *flags = [NSMutableArray array];
        if ([primaryIDs containsObject:col[@"id"]]) [flags addObject:@"主键"];
        [flags addObject:[effective[@"required"] boolValue] ? @"必填" : @"可空"];
        if ([col[@"identity"] boolValue]) [flags addObject:@"自增"];
        [lines addObject:ColumnInspectorText(@"", [flags componentsJoinedByString:@"  ·  "])];

        NSString *defaultValue = SSString(effective, @"default");
        if (defaultValue.length) [lines addObject:ColumnInspectorText(@"默认值", defaultValue)];
        NSString *domainID = SSString(col, @"domainID");
        if (domainID.length) {
            NSDictionary *domain = SSRow(domains, domainID);
            NSString *label = domain ? SSString(domain, @"name") : domainID;
            if ([col[@"domainValuesFixed"] boolValue]) label = [label stringByAppendingString:@"（覆盖域属性）"];
            [lines addObject:ColumnInspectorText(@"域", label)];
        }
        NSString *sequenceID = SSString(col, @"sequenceID");
        if (sequenceID.length) {
            NSDictionary *sequence = SSRow(sequences, sequenceID);
            [lines addObject:ColumnInspectorText(@"序列", sequence ? SSGraphName(sequence) : sequenceID)];
        }
        NSString *origin = SSString(col, @"inheritedFrom");
        if (origin.length) [lines addObject:ColumnInspectorText(@"继承自", origin)];
        NSString *comment = SSString(col,@"comment");
        if (comment.length) [lines addObject:ColumnInspectorText(@"备注", comment)];
        NSDictionary *statistics = col[@"statistics"];
        if ([statistics isKindOfClass:NSDictionary.class]) {
            [lines addObject:ColumnInspectorText(@"统计", [NSString stringWithFormat:@"%@ 行  ·  %@ 个空值  ·  %@ 个不同值  ·  平均 %@ 字节",
                statistics[@"rows"], statistics[@"nulls"], statistics[@"distinct"], statistics[@"avgBytes"]])];
        }

        NSStackView *row = SSStack(lines, NSUserInterfaceLayoutOrientationVertical, 3);
        for (NSView *line in lines) [line.widthAnchor constraintEqualToAnchor:row.widthAnchor].active = YES;
        [views addObject:row];
    }
}
- (void)changeInspectorTab:(NSSegmentedControl *)sender {
    self.viewingColumns = sender.selectedSegment == 1;
    [self updateInspector];
    [self.inspectorDocument scrollPoint:NSZeroPoint];
}
- (void)jumpToReference:(NSButton *)sender { [self selectReference:sender.identifier]; }

- (NSString *)edit:(NSDictionary *)edit label:(NSString *)label {
    NSError *error = nil;
    NSMutableDictionary *change = [edit mutableCopy];
    if (!change[@"diagramID"]) change[@"diagramID"] = self.activeDiagramID ?: @"";
    if (![self.document applyEdit:change name:label error:&error]) return error.localizedDescription;
    return nil;
}

- (void)openTable:(NSString *)identifier {
    NSDictionary *table = SSRow(SSArray(self.document.model, @"tables"), identifier);
    __weak typeof(self) weakSelf = self;
    SSEditTable(self.view.window, self.document.model, table, ^NSString *(NSDictionary *value) {
        typeof(self) self = weakSelf;
        NSString *err = [self edit:@{@"operation":@"table", @"table":value} label:identifier.length ? @"编辑数据表" : @"新建数据表"];
        if (!err) [self selectTable:value[@"id"] reveal:YES];
        return err;
    });
}
- (void)openReference:(NSString *)identifier {
    NSDictionary *model = self.document.model;
    NSArray *tables = SSArray(model,@"tables");
    if (!tables.count) { SSShowError(self.view.window, SSError(@"添加数据表后即可创建外键。")); return; }
    NSDictionary *reference = SSRow(SSArray(model,@"references"),identifier);
    __weak typeof(self) weakSelf = self;
    SSEditReference(self.view.window, model, reference, self.selectedTable, ^NSString *(NSDictionary *value) {
        typeof(self) self = weakSelf;
        NSString *err = [self edit:@{@"operation":@"reference", @"reference":value} label:identifier.length ? @"编辑外键" : @"新建外键"];
        if (!err) [self selectReference:value[@"id"]];
        return err;
    });
}
- (void)jumpToGraphObject:(NSButton *)sender { [self selectTable:sender.identifier reveal:YES]; }

- (void)openInheritance:(NSDictionary *)object {
    __weak typeof(self) weakSelf = self;
    SSEditInheritance(self.view.window, self.document.model[@"graph"], object, self.selectedTable ?: @"", ^NSString *(NSDictionary *value) {
        typeof(self) self = weakSelf;
        NSString *error = [self edit:value label:object ? @"编辑继承" : @"新建继承"];
        if (!error) [self selectTable:SSString(value[@"object"], @"id") reveal:YES];
        return error;
    });
}

- (IBAction)newInheritance:(id)sender { [self openInheritance:nil]; }

- (IBAction)drawInheritance:(id)sender {
    self.diagram.relationshipTool = [self.diagram.relationshipTool isEqual:@"Inheritance"] ? @"" : @"Inheritance";
    if (self.diagram.relationshipTool.length) [self.view.window makeFirstResponder:self.diagram];
    [self refreshCanvas];
}

- (void)openGraphObject:(NSString *)identifier {
    NSDictionary *object = [self graphObject:identifier];
    if ([object[@"class"] isEqual:@"InheritanceLink"]) {
        object = [self graphObject:SSString(SSArray(object[@"references"], @"Object1").firstObject, @"id")];
    }
    if ([object[@"class"] isEqual:@"EntityAttribute"]) {
        NSDictionary *owner = [self graphObject:SSString(object, @"parentID")];
        if ([owner[@"class"] isEqual:@"Inheritance"]) object = owner;
    }
    if ([object[@"class"] isEqual:@"Inheritance"]) {
        [self openInheritance:object];
        return;
    }
    __weak typeof(self) weakSelf = self;
    SSEditGraphObject(self.view.window, self.document.model, object, self.selectedTable, ^NSString *(NSDictionary *value) {
        typeof(self) self = weakSelf;
        NSString *error = [self edit:@{@"operation":@"graphObject", @"object":value} label:identifier.length ? @"编辑模型对象" : @"新建模型对象"];
        if (error) return error;
        if (SSRow(self.graphDiagrams, value[@"id"])) [self switchDiagram:value[@"id"]];
        else [self selectTable:value[@"id"] reveal:YES];
        return nil;
    });
}

- (IBAction)drawEAMRelationship:(NSMenuItem *)sender {
    self.diagram.relationshipTool = sender.representedObject ?: @"";
    [self refreshCanvas];
}

- (IBAction)cancelEAMRelationship:(id)sender {
    self.diagram.relationshipTool = @"";
    [self refreshCanvas];
}

- (void)diagramDidCancelRelationshipTool:(SSDiagram *)diagram {
    [self refreshCanvas];
}

- (void)diagram:(SSDiagram *)diagram createRelationship:(NSString *)kind from:(NSString *)sourceID to:(NSString *)targetID {
    if ([kind isEqual:@"Inheritance"]) {
        NSString *error = [self edit:@{@"operation":@"linkInheritance", @"ids":@[sourceID, targetID]} label:@"绘制继承"];
        if (error) SSShowError(self.view.window, SSError(error));
        return;
    }
    NSArray *objects = SSArray(self.document.model[@"graph"], @"objects");
    NSDictionary *source = SSRow(objects, sourceID), *target = SSRow(objects, targetID);
    BOOL valid = NO;
    if ([kind isEqual:@"Impact"]) {
        if (SSEAMPlan(source) && SSEAMAsset(target)) valid = YES;
        else if (SSEAMAsset(source) && SSEAMPlan(target)) { NSDictionary *swap = source; source = target; target = swap; valid = YES; }
    } else if ([kind isEqual:@"Fulfillment"]) {
        if (SSEAMPlan(source) && [SSString(target, @"class") isEqual:@"Goal"]) valid = YES;
        else if ([SSString(source, @"class") isEqual:@"Goal"] && SSEAMPlan(target)) { NSDictionary *swap = source; source = target; target = swap; valid = YES; }
    } else if ([kind isEqual:@"RoleAssociation"]) {
        if (SSEAMAsset(source) && SSEAMRolePlayer(target)) valid = YES;
        else if (SSEAMRolePlayer(source) && SSEAMAsset(target)) { NSDictionary *swap = source; source = target; target = swap; valid = YES; }
    }
    if (!valid) {
        NSString *message = [kind isEqual:@"Impact"] ? @"影响关系需要连接计划、项目或举措与企业架构对象。" :
            ([kind isEqual:@"Fulfillment"] ? @"目标达成关系需要连接计划、项目或举措与目标。" :
             @"角色关联需要连接企业架构对象与人员、组织单元或角色。");
        SSShowError(self.view.window, SSError(message));
        return;
    }

    NSDictionary *sourceReference = @{ @"id":SSString(source, @"id"), @"class":SSString(source, @"class") };
    NSDictionary *targetReference = @{ @"id":SSString(target, @"id"), @"class":SSString(target, @"class") };
    NSString *name = [NSString stringWithFormat:@"%@ → %@", SSGraphName(source), SSGraphName(target)];
    NSDictionary *seed = @{
        @"id":NSUUID.UUID.UUIDString,
        @"class":kind,
        @"parentID":SSString(self.document.model[@"graph"], @"rootID"),
        @"attributes":@{@"Name":name, @"Code":name},
        @"references":@{@"Object1":@[sourceReference], @"Object2":@[targetReference]}
    };
    __weak typeof(self) weakSelf = self;
    SSEditGraphObject(self.view.window, self.document.model, seed, SSString(self.document.model[@"graph"], @"rootID"), ^NSString *(NSDictionary *value) {
        typeof(self) self = weakSelf;
        NSString *error = [self edit:@{@"operation":@"graphObject", @"object":value} label:@"新建 EAM 关系"];
        if (!error) [self selectTable:value[@"id"] reveal:NO];
        return error;
    });
}

- (NSString *)saveFactMeasureObject:(NSDictionary *)value label:(NSString *)label {
    NSMutableDictionary *object = [value mutableCopy];
    [object removeObjectForKey:@"measureRestrictions"];
    NSString *error = [self edit:@{@"operation":@"advancedObject", @"object":object,
        @"measureRestrictions":value[@"measureRestrictions"]} label:label];
    if (!error) [self selectTable:value[@"id"] reveal:NO];
    return error;
}

- (void)openPhysical:(NSString *)kind identifier:(NSString *)identifier {
    NSDictionary *object = SSRow(SSArray(self.document.model, SSPhysicalCollections()[kind]), identifier);
    if ([kind isEqual:@"advancedObject"]) {
        if ([object[@"class"] isEqual:@"Shortcut"] && [object[@"collection"] isEqual:@"Tables"]) {
            [self manageTableReuse:nil];
            return;
        }
        if ([SSString(object, @"class") isEqual:@"MeasureRestriction"]) {
            object = SSRow(SSArray(self.document.model, @"physicalObjects"), SSString(object, @"parentID"));
        }
        __weak typeof(self) weakSelf = self;
        SSEditAdvancedObject(self.view.window, self.document.model, object, self.selectedTable, ^NSString *(NSDictionary *value) {
            if (value[@"measureRestrictions"]) return [weakSelf saveFactMeasureObject:value label:@"编辑事实度量"];
            NSString *cubeID = SSString(value, @"cubeID");
            NSMutableDictionary *editObject = [value mutableCopy];
            [editObject removeObjectForKey:@"cubeID"];
            NSString *error = [weakSelf edit:@{@"operation":kind, @"object":editObject, @"cubeID":cubeID} label:@"编辑物理对象"];
            if (!error) [weakSelf selectTable:value[@"id"] reveal:NO];
            return error;
        });
        return;
    }
    if ([kind isEqual:@"diagram"] && !object && [identifier isEqual:@"main-diagram"]) {
        NSString *name = SSString(self.document.model, @"diagram");
        object = @{@"id":identifier, @"name":name, @"code":name};
    }
    __weak typeof(self) weakSelf = self;
    SSEditPhysicalObject(self.view.window, kind, self.document.model, object, ^NSString *(NSDictionary *value) {
        typeof(self) self = weakSelf;
        NSString *label = [NSString stringWithFormat:@"%@%@", identifier.length ? @"编辑" : @"新建", SSPhysicalLabels()[kind]];
        NSDictionary *change = @{@"operation":kind, kind:value, @"cascade":value[@"cascade"] ?: @NO};
        NSString *error = [self edit:change label:label];
        if (!error) {
            if ([kind isEqual:@"diagram"]) [self switchDiagram:value[@"id"]];
            else [self selectTable:value[@"id"] reveal:YES];
        }
        return error;
    });
}

- (void)editSelected:(id)sender {
    if (self.document.model[@"graph"]) {
        [self openGraphObject:self.selectedTable.length ? self.selectedTable : self.activeDiagramID];
        return;
    }
    if ([self.selectedKind isEqual:@"table"]) [self openTable:self.selectedTable];
    else if ([self.selectedKind isEqual:@"advancedObject"] &&
        [SSString(SSRow(SSArray(self.document.model, @"physicalObjects"), self.selectedTable), @"class") isEqual:@"TableMapping"])
        [self editPDMMapping:nil];
    else if (self.selectedKind.length) [self openPhysical:self.selectedKind identifier:self.selectedTable];
    else if (self.selectedReference.length) [self openReference:self.selectedReference];
    else [self openPhysical:@"diagram" identifier:self.activeDiagramID.length ? self.activeDiagramID : @"main-diagram"];
}
- (IBAction)newDomain:(id)sender { [self openPhysical:@"domain" identifier:@""]; }
- (IBAction)newAdvancedObject:(id)sender { [self openPhysical:@"advancedObject" identifier:@""]; }
- (NSString *)selectedFactID {
    NSArray *objects = SSArray(self.document.model, @"physicalObjects");
    NSDictionary *selected = SSRow(objects, self.selectedTable);
    if ([SSString(selected, @"class") isEqual:@"MeasureRestriction"]) selected = SSRow(objects, SSString(selected, @"parentID"));
    if ([SSString(selected, @"class") isEqual:@"Fact"]) return SSString(selected, @"id");
    if ([SSString(selected, @"class") isEqual:@"Cube"]) return SSArray(selected[@"references"], @"Fact").firstObject[@"id"] ?: @"";
    NSDictionary *fact = SSRow(objects, SSString(selected, @"parentID"));
    return [SSString(fact, @"class") isEqual:@"Fact"] ? SSString(fact, @"id") : @"";
}

- (IBAction)newFactMeasure:(id)sender {
    NSString *factID = self.selectedFactID;
    if (!factID.length) return;
    __weak typeof(self) weakSelf = self;
    SSCreateFactMeasure(self.view.window, self.document.model, factID, ^NSString *(NSDictionary *value) {
        return [weakSelf saveFactMeasureObject:value label:@"新建事实度量"];
    });
}

- (IBAction)newCubeDimensionAssociation:(id)sender {
    __weak typeof(self) weakSelf = self;
    SSCreateCubeDimensionAssociation(self.view.window, self.document.model, ^NSString *(NSDictionary *value) {
        typeof(self) self = weakSelf;
        NSString *cubeID = SSString(value, @"cubeID");
        NSMutableDictionary *object = [value mutableCopy];
        [object removeObjectForKey:@"cubeID"];
        NSDictionary *edit = @{@"operation":@"advancedObject", @"object":object, @"cubeID":cubeID};
        NSString *error = [self edit:edit label:@"新建 Cube 维度关联"];
        if (!error) [self selectTable:value[@"id"] reveal:NO];
        return error;
    });
}
- (IBAction)newDimensionHierarchy:(id)sender {
    NSString *dimensionID = self.selectedTable;
    NSDictionary *selected = SSRow(SSArray(self.document.model, @"physicalObjects"), dimensionID);
    if (![SSString(selected, @"class") isEqual:@"Dimension"]) {
        selected = nil;
        for (NSDictionary *object in SSArray(self.document.model, @"physicalObjects")) {
            if ([SSString(object, @"class") isEqual:@"Dimension"]) {
                selected = object;
                break;
            }
        }
        dimensionID = SSString(selected, @"id");
    }
    if (!dimensionID.length) return;
    __weak typeof(self) weakSelf = self;
    SSCreateDimensionHierarchy(self.view.window, self.document.model, dimensionID, ^NSString *(NSDictionary *value) {
        typeof(self) self = weakSelf;
        NSString *error = [self edit:@{@"operation":@"advancedObject", @"object":value} label:@"新建维度层级"];
        if (!error) [self selectTable:value[@"id"] reveal:NO];
        return error;
    });
}
- (IBAction)newView:(id)sender { [self openPhysical:@"view" identifier:@""]; }
- (IBAction)newPackage:(id)sender { [self openPhysical:@"package" identifier:@""]; }
- (IBAction)newDiagram:(id)sender { [self openPhysical:@"diagram" identifier:@""]; }
- (IBAction)makeDefaultDiagram:(id)sender {
    if (!self.activeDiagramID.length) return;
    NSString *error = [self edit:@{@"operation":@"defaultDiagram"} label:@"设置默认图"];
    if (error) SSShowError(self.view.window, SSError(error));
}
- (IBAction)toggleSymbol:(id)sender {
    NSDictionary *object = SSRow(SSArray(self.document.model, @"physicalObjects"), self.selectedTable);
    BOOL shortcut = [object[@"class"] isEqual:@"Shortcut"] && [object[@"collection"] isEqual:@"Tables"];
    if (!shortcut && ![@[@"table", @"view"] containsObject:self.selectedKind]) return;
    BOOL visible = SSRow(SSArray(self.diagram.model, @"tables"), self.selectedTable) != nil;
    NSString *error = [self edit:@{@"operation":visible ? @"hideSymbol" : @"showSymbol", @"id":self.selectedTable}
        label:visible ? @"从图中隐藏符号" : @"在图中显示符号"];
    if (error) SSShowError(self.view.window, SSError(error));
    else if (!visible) [self.diagram revealTable:self.selectedTable];
}
- (IBAction)newTable:(id)sender {
    if (self.document.model[@"graph"]) [self openGraphObject:@""];
    else [self openTable:@""];
}
- (IBAction)newReference:(id)sender { [self openReference:@""]; }
- (IBAction)layoutTables:(id)sender {
    if (!SSArray(self.diagram.model,@"tables").count) return;
    NSString *error = [self edit:@{@"operation":@"layout"} label:@"自动布局"];
    if (error) SSShowError(self.view.window, SSError(error));
    else [self zoomFit:nil];
}
- (IBAction)modelSettings:(id)sender {
    __weak typeof(self) weakSelf = self;
    SSEditModel(self.view.window, self.document.model, ^NSString *(NSDictionary *value) {
        NSMutableDictionary *change = [value mutableCopy];
        change[@"operation"] = @"settings";
        return [weakSelf edit:change label:@"模型设置"];
    });
}
- (IBAction)checkModel:(id)sender {
    NSError *error = nil;
    NSString *command = [SSString(self.document.model[@"graph"], @"kind") isEqual:@"dmm"] ? @"validateReplication" : @"validate";
    NSDictionary *result = SSRun(@{@"command":command, @"model":self.document.model}, &error);
    if (result) {
        __weak typeof(self) weakSelf = self;
        SSShowIssues(self.view.window, SSArray(result,@"issues"), ^(NSString *identifier) {
            typeof(self) self = weakSelf;
            for (NSDictionary *table in SSArray(self.document.model, @"tables")) {
                if ([SSArray(table, @"columns") filteredArrayUsingPredicate:
                    [NSPredicate predicateWithFormat:@"id == %@", identifier]].count) {
                    self.viewingColumns = YES;
                    [self selectTable:SSString(table, @"id") reveal:YES];
                    return;
                }
            }
            [self selectTable:identifier reveal:YES];
        });
    }
    else SSShowError(self.view.window,error);
}
- (IBAction)exportSQL:(id)sender { SSPreviewSQL(self.view.window,self.document.model); }
- (IBAction)checkReplication:(id)sender { [self checkModel:sender]; }
- (IBAction)exportReplicationSQL:(id)sender {
	NSAlert *alert = [[NSAlert alloc] init];
	alert.messageText = @"导出 Replication Server 脚本";
	alert.informativeText = @"数据服务器连接需要先在对应的 Replication Server 中配置。包含函数复制定义的发布使用无物化订阅。";
	NSView *options = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, 360, 78)];
	NSButton *materialize = [NSButton checkboxWithTitle:@"表复制订阅物化现有数据" target:nil action:nil];
	materialize.frame = NSMakeRect(0, 54, 350, 20);
	materialize.state = NSControlStateValueOn;
	NSButton *dropBeforeCreate = [NSButton checkboxWithTitle:@"先删除现有订阅和发布" target:nil action:nil];
	dropBeforeCreate.frame = NSMakeRect(0, 30, 350, 20);
	NSButton *includeComments = [NSButton checkboxWithTitle:@"脚本包含说明注释" target:nil action:nil];
	includeComments.frame = NSMakeRect(0, 6, 350, 20);
	includeComments.state = NSControlStateValueOn;
	[options addSubview:materialize];
	[options addSubview:dropBeforeCreate];
	[options addSubview:includeComments];
	alert.accessoryView = options;
	[alert addButtonWithTitle:@"导出…"];
	[alert addButtonWithTitle:@"取消"];
	[alert beginSheetModalForWindow:self.view.window completionHandler:^(NSModalResponse response) {
		if (response != NSAlertFirstButtonReturn) return;
		NSError *error = nil;
		NSDictionary *replicationOptions = @{
			@"materializeSubscriptions":@(materialize.state == NSControlStateValueOn),
			@"dropBeforeCreate":@(dropBeforeCreate.state == NSControlStateValueOn),
			@"includeComments":@(includeComments.state == NSControlStateValueOn)
		};
		NSDictionary *result = SSRun(@{@"command":@"exportReplicationSQL", @"model":self.document.model,
			@"replication":replicationOptions}, &error);
		if (!result) { SSShowError(self.view.window, error); return; }
		[self saveExchange:[SSString(result, @"text") dataUsingEncoding:NSUTF8StringEncoding] extension:@"sql"];
	}];
}
- (IBAction)reverseReplicationSQL:(id)sender {
    [self chooseFile:@[@"sql", @"txt"] completion:^(NSURL *url) {
        NSError *error = nil;
        NSDictionary *result = SSRun(@{@"command":@"reverseReplicationSQL", @"path":url.path}, &error);
        if (!result) { SSShowError(self.view.window, error); return; }
        [(id<SSModelPresenter>)NSApp.delegate presentModel:result[@"model"]];
    }];
}
- (IBAction)exportDiagram:(id)sender {
    NSSavePanel *panel = [NSSavePanel savePanel];
    NSPopUpButton *formats = [[NSPopUpButton alloc] initWithFrame:NSMakeRect(0, 0, 170, 30) pullsDown:NO];
    [formats addItemsWithTitles:@[@"PNG", @"JPEG", @"PDF", @"SVG"]];
    formats.target = self;
    formats.action = @selector(changeDiagramFormat:);
    panel.accessoryView = formats;
    panel.allowedContentTypes = @[UTTypePNG];
    panel.nameFieldStringValue = [self.canvasName.stringValue stringByAppendingPathExtension:@"png"];
    [panel beginSheetModalForWindow:self.view.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSError *error = nil;
        NSString *format = formats.titleOfSelectedItem.lowercaseString;
        NSData *data = nil;
        if ([format isEqual:@"svg"]) {
            NSDictionary *result = SSRun(@{@"command":@"diagramSVG", @"canvas":self.diagram.model}, &error);
            if (result) data = [SSString(result, @"text") dataUsingEncoding:NSUTF8StringEncoding];
        } else data = [self.diagram dataForExportFormat:format error:&error];
        if (!data || ![data writeToURL:panel.URL options:NSDataWritingAtomic error:&error]) SSShowError(self.view.window, error);
    }];
}
- (void)changeDiagramFormat:(NSPopUpButton *)sender {
    NSSavePanel *panel = (NSSavePanel *)sender.window;
    NSString *format = sender.titleOfSelectedItem.lowercaseString;
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:format] ?: UTTypeData];
    panel.nameFieldStringValue = [panel.nameFieldStringValue.stringByDeletingPathExtension stringByAppendingPathExtension:format];
}
- (IBAction)printDiagram:(id)sender { [self.diagram printDiagram:self.view.window]; }
- (IBAction)exportPDM:(id)sender {
    NSString *ext = SSString(self.document.model[@"graph"], @"kind");
    [self exportExchange:@"exportPDM" extension:ext.length ? ext : @"pdm"];
}
- (IBAction)exportBPMN:(id)sender {
    [self exportExchange:@"exportBPMN" extension:@"bpmn"];
}
- (IBAction)exportBPEL:(id)sender {
    [self exportExchange:@"exportBPEL" extension:@"bpel"];
}
- (IBAction)exportXMI:(id)sender {
    [self exportExchange:@"exportXMI" extension:@"xmi"];
}
- (IBAction)generateEclipse:(id)sender {
    NSSavePanel *panel = [NSSavePanel savePanel];
    panel.prompt = @"生成";
    panel.message = @"为 Eclipse 项目选择位置和新目录名。";
    panel.nameFieldStringValue = [SSString(self.document.model, @"name").lastPathComponent stringByReplacingOccurrencesOfString:@":" withString:@"-"];
    NSWindow *window = self.view.window;
    [panel beginSheetModalForWindow:window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSURL *directory = panel.URL;
        NSError *error = nil;
        NSDictionary *result = SSRun(@{@"command":@"generateEclipse", @"path":directory.path, @"model":self.document.model}, &error);
        if (!result) {
            SSShowError(window, error);
            return;
        }
        NSArray *warnings = SSArray(result, @"warnings");
        if (warnings.count) {
            NSAlert *notice = [[NSAlert alloc] init];
            notice.messageText = @"Eclipse 项目已生成";
            notice.informativeText = [warnings componentsJoinedByString:@"\n"];
            [notice beginSheetModalForWindow:window completionHandler:nil];
        }
        [NSWorkspace.sharedWorkspace activateFileViewerSelectingURLs:@[directory]];
    }];
}
- (IBAction)syncJava:(id)sender {
    NSWindow *window = self.view.window;
    SSChooseJavaSource(window, ^(NSURL *directory, NSString *jdk) {
        NSDictionary *before = self.document.model;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            NSError *error = nil;
            NSDictionary *result = SSRun(@{@"command":@"syncJava", @"path":directory.path, @"value":jdk, @"model":before}, &error);
            dispatch_async(dispatch_get_main_queue(), ^{
                if (!result) SSShowError(window, error);
                else if (self.document.model != before) SSShowError(window, SSError(@"同步期间模型已修改，请重新读取 Java 源码。"));
                else [self.document replaceModel:result[@"model"] actionName:@"从 Java 源码更新模型"];
            });
        });
    });
}
- (IBAction)importWorkItems:(id)sender {
    SSConnectWorkItems(self.view.window, self.document, self.selectedTable ?: @"", NO, NO);
}
- (IBAction)updateWorkItem:(id)sender {
    SSConnectWorkItems(self.view.window, self.document, self.selectedTable ?: @"", YES, NO);
}
- (IBAction)createWorkItem:(id)sender {
    SSConnectWorkItems(self.view.window, self.document, self.selectedTable ?: @"", NO, YES);
}
- (IBAction)showWorkItem:(id)sender {
    NSDictionary *requirement = SSRow(SSArray(self.document.model[@"graph"], @"objects"), self.selectedTable);
    NSURL *url = [NSURL URLWithString:SSString(requirement[@"attributes"], @"AzureDevOps.URL")];
    if ([url.scheme.lowercaseString isEqual:@"https"] && url.host.length) [NSWorkspace.sharedWorkspace openURL:url];
}
- (IBAction)exportSIMUL8:(id)sender {
    [self exportExchange:@"exportSIMUL8" extension:@"xs8"];
}
- (IBAction)exportXMLDefinition:(id)sender {
    NSString *target = SSString(self.document.model[@"graph"], @"target");
    NSString *extension = [target hasPrefix:@"Document Type Definition"] ? @"dtd" :
        ([target hasPrefix:@"XML-Data Reduced"] ? @"xdr" : @"xsd");
    NSError *error = nil;
    NSDictionary *result = SSRun(@{@"command":@"exportXMLDefinition", @"model":self.document.model, @"value":extension}, &error);
    if (!result) { SSShowError(self.view.window, error); return; }
    __weak typeof(self) weakSelf = self;
    SSPreviewXMLDefinition(self.view.window, SSString(result, @"text"), extension, ^(NSData *data) {
        [weakSelf saveExchange:data extension:extension];
    });
}
- (BOOL)canUpdateXMLFromURL {
    NSDictionary *graph = self.document.model[@"graph"];
    return [SSString(graph, @"kind") isEqual:@"xsm"] && [SSString(graph, @"target") hasPrefix:@"XML Schema Definition"];
}
- (IBAction)updateXMLDefinition:(id)sender {
    if (![SSString(self.document.model[@"graph"], @"kind") isEqual:@"xsm"]) return;
    [self chooseFile:@[@"xsd", @"dtd", @"xdr"] completion:^(NSURL *url) {
        [self prepareXMLUpdateFromURL:url];
    }];
}
- (IBAction)updateXMLDefinitionFromURL:(id)sender {
    if (!self.canUpdateXMLFromURL) return;
    __weak typeof(self) weakSelf = self;
    [(id<SSModelPresenter>)NSApp.delegate chooseXSDURLInWindow:self.view.window updating:YES completion:^(NSURL *url) {
        [weakSelf prepareXMLUpdateFromURL:url];
    }];
}
- (void)prepareXMLUpdateFromURL:(NSURL *)url {
    NSDictionary *baseline = self.document.model;
    NSString *path = url.isFileURL ? url.path : url.absoluteString;
    __weak typeof(self) weakSelf = self;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        NSError *error = nil;
        NSDictionary *result = SSRun(@{@"command":@"prepareXMLUpdate", @"model":baseline, @"path":path}, &error);
        dispatch_async(dispatch_get_main_queue(), ^{
            typeof(self) self = weakSelf;
            NSWindow *window = self.viewIfLoaded.window;
            if (!window) return;
            if (!result) { SSShowError(window, error); return; }
            if (![self.document.model isEqual:baseline]) {
                SSShowError(window, SSError(@"当前 XML 模型已修改，请重新载入定义文件进行比较。"));
                return;
            }
            NSError *encodingError = nil;
            NSData *json = [NSJSONSerialization dataWithJSONObject:result[@"other"] options:0 error:&encodingError];
            if (!json) { SSShowError(window, encodingError); return; }
            NSString *incoming = [[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding];
            NSArray *warnings = SSArray(result, @"warnings");
            NSString *notice = warnings.count ? [NSString stringWithFormat:@"有 %lu 条关联模式说明。%@",
                (unsigned long)warnings.count, warnings.firstObject] : @"";
            SSShowComparisonWithNotice(window, SSArray(result, @"changes"), notice, ^NSString *(NSDictionary *selection) {
                typeof(self) self = weakSelf;
                if (![self.document.model isEqual:baseline]) return @"当前 XML 模型已修改，请重新比较。";
                NSError *mergeError = nil;
                NSDictionary *updated = SSRun(@{@"command":@"mergeXMLUpdate", @"model":baseline, @"value":incoming,
                    @"changeIDs":selection[@"changeIDs"]}, &mergeError);
                if (!updated) return mergeError.localizedDescription ?: @"无法合并 XML 定义。";
                NSDictionary *merged = updated[@"model"];
                [self.document replaceModel:merged actionName:@"从定义更新 XML 模型"];
                NSMutableSet *relatedIDs = [NSMutableSet set];
                for (NSDictionary *trace in SSArray(merged, @"traces")) {
                    if ([SSString(trace, @"kind") isEqual:@"XML 模式引用"]) {
                        [relatedIDs addObject:SSString(trace[@"from"], @"documentID")];
                    }
                }
                NSArray *related = SSArray(result, @"relatedModels");
                [NSRunLoop.mainRunLoop performBlock:^{
                    for (NSDictionary *model in related) {
                        if ([relatedIDs containsObject:SSString(model, @"documentID")]) {
                            [(id<SSModelPresenter>)NSApp.delegate presentModel:model];
                        }
                    }
                }];
                return nil;
            });
        });
    });
}
- (IBAction)exportWord:(NSMenuItem *)sender {
    NSError *error = nil;
    NSDictionary *result = SSRun(@{@"command":@"exportWord", @"model":self.document.model, @"value":sender.representedObject ?: @"headings"}, &error);
    NSData *data = [[NSData alloc] initWithBase64EncodedString:SSString(result, @"data") options:0];
    if (!data.length) { SSShowError(self.view.window, error ?: SSError(@"无法生成 Word 文档。")); return; }
    [self saveExchange:data extension:@"docx"];
}
- (IBAction)syncWord:(id)sender {
    [self chooseFile:@[@"docx"] completion:^(NSURL *url) {
        NSError *error = nil;
        NSDictionary *result = SSRun(@{@"command":@"syncWord", @"model":self.document.model, @"path":url.path}, &error);
        if (result) [self.document replaceModel:result[@"model"] actionName:@"从 Word 更新需求"];
        else SSShowError(self.view.window, error);
    }];
}
- (void)exportExchange:(NSString *)command extension:(NSString *)ext {
    NSError *error = nil;
    NSDictionary *result = SSRun(@{@"command":command, @"model":self.document.model, @"id":self.activeDiagramID ?: @""}, &error);
    if (!result) {
        SSShowError(self.view.window,error);
        return;
    }
    NSData *data = [SSString(result, @"text") dataUsingEncoding:NSUTF8StringEncoding];
    NSArray *warnings = SSArray(result, @"warnings");
    if (!warnings.count) { [self saveExchange:data extension:ext]; return; }
    NSAlert *alert = [[NSAlert alloc] init];
    alert.messageText = [NSString stringWithFormat:@"检查 %@ 导出范围", ext.uppercaseString];
    NSArray *visible = [warnings subarrayWithRange:NSMakeRange(0, MIN(8, warnings.count))];
    alert.informativeText = [visible componentsJoinedByString:@"\n"];
    if (warnings.count > visible.count) {
        alert.informativeText = [alert.informativeText stringByAppendingFormat:@"\n另有 %lu 条说明。", warnings.count - visible.count];
    }
    [alert addButtonWithTitle:@"继续导出…"];
    [alert addButtonWithTitle:@"取消"];
    [alert beginSheetModalForWindow:self.view.window completionHandler:^(NSModalResponse answer) {
        if (answer == NSAlertFirstButtonReturn) [self saveExchange:data extension:ext];
    }];
}
- (void)saveExchange:(NSData *)data extension:(NSString *)ext {
    NSSavePanel *panel = [NSSavePanel savePanel];
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:ext] ?: UTTypeXML];
    panel.nameFieldStringValue = [SSString(self.document.model,@"name") stringByAppendingPathExtension:ext];
    [panel beginSheetModalForWindow:self.view.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSError *saveError = nil;
        if (![data writeToURL:panel.URL options:NSDataWritingAtomic error:&saveError]) {
            SSShowError(self.view.window,saveError);
        }
    }];
}
- (void)chooseFile:(NSArray<NSString *> *)extensions completion:(void (^)(NSURL *))completion {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    NSMutableArray *types = [NSMutableArray array];
    for (NSString *extension in extensions) {
        UTType *type = [UTType typeWithFilenameExtension:extension];
        if (type) [types addObject:type];
    }
    panel.allowedContentTypes = types;
    [panel beginSheetModalForWindow:self.view.window completionHandler:^(NSModalResponse response) {
        if (response == NSModalResponseOK) completion(panel.URL);
    }];
}

- (IBAction)generateDataModel:(id)sender {
    NSDictionary *model = self.document.model;
    __weak typeof(self) weakSelf = self;
    SSChooseGeneration(self.view.window, model, ^NSString *(NSDictionary *options) {
        NSError *error = nil;
        NSDictionary *result = SSRun(@{@"command":@"generateModel", @"model":model, @"generation":options}, &error);
        if (!result) return error.localizedDescription;
        [(id<SSModelPresenter>)NSApp.delegate presentModel:result[@"model"]];
        return nil;
    }, ^NSString *(NSDictionary *options) {
        typeof(self) self = weakSelf;
        if (!self) return @"源模型窗口已关闭。";
        NSString *targetPath = SSString(options, @"targetPath");
        NSError *error = nil;
        NSDictionary *opened = SSRun(@{@"command":@"open", @"path":targetPath}, &error);
        NSDictionary *target = opened[@"model"];
        if (!target) return error.localizedDescription ?: @"无法打开现有生成模型。";
        NSMutableDictionary *generation = [options mutableCopy];
        [generation removeObjectForKey:@"targetPath"];
        NSString *targetKind = SSString(target[@"graph"], @"kind");
        generation[@"kind"] = targetKind.length ? targetKind : @"pdm";
        if (!targetKind.length) generation[@"dialect"] = SSString(target, @"dialect");
        NSDictionary *prepared = SSRun(@{@"command":@"prepareModelUpdate", @"model":target,
            @"models":@[model], @"generation":generation}, &error);
        if (!prepared) return error.localizedDescription ?: @"无法更新模型生成结果。";
        NSArray *changes = SSArray(prepared, @"changes");
        if (!changes.count) {
            NSAlert *alert = [[NSAlert alloc] init];
            alert.messageText = @"没有发现源模型变更";
            alert.informativeText = @"现有生成模型已经包含当前源模型中的对象。";
            [alert beginSheetModalForWindow:self.view.window completionHandler:nil];
            return nil;
        }
        NSError *encodingError = nil;
        NSData *data = [NSJSONSerialization dataWithJSONObject:prepared[@"other"] options:0 error:&encodingError];
        if (!data) return encodingError.localizedDescription ?: @"无法准备模型更新差异。";
        NSString *incoming = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
        SSShowComparison(self.view.window, changes, ^NSString *(NSDictionary *selection) {
            NSError *mergeError = nil;
            NSDictionary *merged = SSRun(@{@"command":@"merge", @"model":target, @"value":incoming,
                @"changeIDs":selection[@"changeIDs"] ?: @[]}, &mergeError);
            if (!merged) return mergeError.localizedDescription ?: @"无法合并生成模型更新。";
            [(id<SSModelPresenter>)NSApp.delegate presentModel:merged[@"model"]];
            return nil;
        });
        return nil;
    });
}
- (IBAction)newPDMMapping:(id)sender {
    if (self.document.model[@"graph"] || !SSArray(self.document.model, @"tables").count) return;
    [self chooseFile:@[@"pdm"] completion:^(NSURL *url) {
        NSError *error = nil;
        NSDictionary *opened = SSRun(@{@"command":@"open", @"path":url.path}, &error);
        NSDictionary *source = opened[@"model"];
        if (!source || !SSArray(source, @"tables").count) {
            SSShowError(self.view.window, error ?: SSError(@"所选文件没有可映射的物理表。"));
            return;
        }
        __weak typeof(self) weakSelf = self;
        SSCreatePDMMapping(self.view.window, source, self.document.model, ^NSString *(NSDictionary *options) {
            typeof(self) self = weakSelf;
            if (!self) return @"当前模型窗口已关闭。";
            NSError *mappingError = nil;
            NSDictionary *result = SSRun(@{@"command":@"createPDMMapping", @"model":self.document.model,
                @"models":@[source], @"pdmMapping":options}, &mappingError);
            if (!result) return mappingError.localizedDescription ?: @"无法创建 PDM 表映射。";
            [self.document replaceModel:result[@"model"] actionName:@"新建 PDM 表映射"];
            return nil;
        });
    }];
}
- (void)openPDMMapping:(NSDictionary *)mapping sourceURL:(NSURL *)url {
    NSError *error = nil;
    NSDictionary *opened = SSRun(@{@"command":@"open", @"path":url.path}, &error);
    NSDictionary *source = opened[@"model"];
    if (!source || !SSArray(source, @"tables").count) {
        SSShowError(self.view.window, error ?: SSError(@"所选文件没有可映射的物理表。"));
        return;
    }
    __weak typeof(self) weakSelf = self;
    SSEditPDMMapping(self.view.window, source, self.document.model, mapping, ^NSString *(NSDictionary *options) {
        typeof(self) self = weakSelf;
        if (!self) return @"当前模型窗口已关闭。";
        NSError *mappingError = nil;
        NSDictionary *result = SSRun(@{@"command":@"createPDMMapping", @"model":self.document.model,
            @"models":@[source], @"pdmMapping":options}, &mappingError);
        if (!result) return mappingError.localizedDescription ?: @"无法更新 PDM 表映射。";
        [self.document replaceModel:result[@"model"] actionName:@"编辑 PDM 表映射"];
        return nil;
    });
}
- (IBAction)editPDMMapping:(id)sender {
    NSDictionary *mapping = SSRow(SSArray(self.document.model, @"physicalObjects"), self.selectedTable);
    if (![SSString(mapping, @"class") isEqual:@"TableMapping"]) return;
    [self chooseFile:@[@"pdm"] completion:^(NSURL *url) {
        [self openPDMMapping:mapping sourceURL:url];
    }];
}
- (IBAction)convertMappingsToETL:(id)sender {
    NSDictionary *target = self.document.model;
    [self chooseFile:@[@"pdm"] completion:^(NSURL *url) {
        NSError *error = nil;
        NSDictionary *opened = SSRun(@{@"command":@"open", @"path":url.path}, &error);
        NSDictionary *source = opened[@"model"];
        if (!source) {
            SSShowError(self.view.window, error ?: SSError(@"无法读取源物理数据模型。"));
            return;
        }
        NSDictionary *result = SSRun(@{@"command":@"convertMappingsToETL", @"model":target,
            @"models":@[source]}, &error);
        if (!result) {
            SSShowError(self.view.window, error);
            return;
        }
        [(id<SSModelPresenter>)NSApp.delegate presentModel:result[@"model"]];
    }];
}
- (IBAction)compareModel:(id)sender {
    NSString *kind = SSString(self.document.model[@"graph"], @"kind");
    NSArray *extensions = kind.length ? @[@"schema", kind] : @[@"schema", @"pdm", @"sql", @"txt", @"sqlite", @"sqlite3", @"db"];
    [self chooseFile:extensions completion:^(NSURL *url) {
        NSDictionary *baseline = self.document.model;
        NSError *error = nil;
        NSDictionary *result = SSRun(@{@"command":@"compare", @"model":baseline, @"path":url.path}, &error);
        if (!result) {
            SSShowError(self.view.window, error);
            return;
        }
        NSData *json = [NSJSONSerialization dataWithJSONObject:result[@"other"] options:0 error:&error];
        if (!json) {
            SSShowError(self.view.window, error);
            return;
        }
        NSString *source = [[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding];
        __weak typeof(self) weakSelf = self;
        SSShowComparison(self.view.window, SSArray(result, @"changes"), ^NSString *(NSDictionary *selection) {
            typeof(self) self = weakSelf;
            NSError *mergeError = nil;
            NSDictionary *merged = SSRun(@{@"command":@"merge", @"model":self.document.model, @"value":source,
                @"changeIDs":selection[@"changeIDs"]}, &mergeError);
            if (!merged) return mergeError.localizedDescription;
            [self.document replaceModel:merged[@"model"] actionName:@"合并模型"];
            return nil;
        });
    }];
}
- (IBAction)databaseMigration:(id)sender {
    [self chooseFile:@[@"sqlite", @"sqlite3", @"db", @"schema", @"pdm", @"sql", @"txt"] completion:^(NSURL *url) {
        BOOL isSQLite = [@[@"db", @"sqlite", @"sqlite3"] containsObject:url.pathExtension.lowercaseString];
        NSError *error = nil;
        NSDictionary *result = SSRun(@{@"command":@"migration", @"model":self.document.model,
            @"path":url.path, @"create":@(isSQLite)}, &error);
        if (result) SSShowMigration(self.view.window, result[@"plan"], url.path);
        else SSShowError(self.view.window, error);
    }];
}
- (IBAction)databaseQuery:(id)sender {
    NSString *code = SSString(SSRow(SSArray(self.document.model, @"tables"), self.selectedTable), @"code");
    [self chooseFile:@[@"sqlite", @"sqlite3", @"db"] completion:^(NSURL *url) {
        NSString *name = [code stringByReplacingOccurrencesOfString:@"\"" withString:@"\"\""];
        NSString *sql = name.length ? [NSString stringWithFormat:@"SELECT * FROM \"%@\" LIMIT 100", name]
            : @"SELECT name, type FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%' ORDER BY type, name";
        SSOpenQuery(self.view.window, url.path, sql);
    }];
}
- (IBAction)databaseStatistics:(id)sender {
    NSDictionary *model = self.document.model;
    NSString *selected = self.selectedTable ?: @"";
    if (!SSRow(SSArray(model, @"tables"), selected)) selected = @"";
    [self chooseFile:@[@"sqlite", @"sqlite3", @"db"] completion:^(NSURL *url) {
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            NSError *error = nil;
            NSDictionary *stats = SSRun(@{@"command":@"statisticsSQLite", @"model":model, @"id":selected, @"path":url.path}, &error);
            dispatch_async(dispatch_get_main_queue(), ^{
                NSWindow *window = self.view.window;
                if (!window) return;
                if (!stats) { SSShowError(window, error); return; }
                SSShowStatistics(window, stats[@"table"], ^NSString *(NSDictionary *value) {
                    if (self.document.model != model) return @"模型已修改，请重新读取列统计。";
                    [self.document replaceModel:stats[@"model"] actionName:@"更新列统计"];
                    return nil;
                });
            });
        });
    }];
}
- (IBAction)testData:(id)sender {
    SSShowDataTool(self.view.window, self.document.model, self.selectedTable, NO);
}
- (IBAction)estimateSize:(id)sender {
    SSShowDataTool(self.view.window, self.document.model, self.selectedTable, YES);
}
- (NSArray<NSDictionary *> *)analysisModels {
    NSDictionary *active = self.document.model;
    NSMutableArray *models = [NSMutableArray arrayWithObject:active];
    NSMutableSet *ids = [NSMutableSet setWithObject:SSString(active, @"documentID")];
    for (SSDocument *document in NSDocumentController.sharedDocumentController.documents) {
        if (![document isKindOfClass:SSDocument.class] || !document.model) continue;
        NSString *identifier = SSString(document.model, @"documentID");
        if (!identifier.length || [ids containsObject:identifier]) continue;
        [models addObject:document.model];
        [ids addObject:identifier];
    }
    return models;
}
- (IBAction)loadDBMS:(id)sender {
    [self chooseFile:@[@"xdb"] completion:^(NSURL *url) {
        NSError *error = nil;
        NSDictionary *result = SSRun(@{@"command":@"useDBMS", @"model":self.document.model, @"path":url.path}, &error);
        if (result) [self.document replaceModel:result[@"model"] actionName:@"载入数据库方言"];
        else SSShowError(self.view.window, error);
    }];
}
- (IBAction)openJDBC:(id)sender {
    SSOpenJDBC(self.view.window, self.document.model[@"graph"] ? nil : self.document.model);
}
- (IBAction)editDBMS:(id)sender {
    __weak typeof(self) weakSelf = self;
    SSEditDBMS(self.view.window, self.document.model[@"dbms"], ^NSString *(NSDictionary *change) {
        typeof(self) self = weakSelf;
        NSError *error = nil;
        NSDictionary *result = SSRun(@{@"command":@"editDBMS", @"model":self.document.model,
            @"id":change[@"id"], @"value":change[@"value"]}, &error);
        if (!result) return error.localizedDescription;
        [self.document replaceModel:result[@"model"] actionName:@"编辑数据库方言"];
        return nil;
    });
}
- (NSString *)analysisSelection {
    return self.selectedReference.length ? self.selectedReference : self.selectedTable;
}
- (IBAction)traceDependencies:(id)sender {
    SSShowAnalysis(self.view.window, [self analysisModels], @"trace", [self analysisSelection]);
}
- (IBAction)dependencyMatrix:(id)sender {
    SSShowAnalysis(self.view.window, [self analysisModels], @"matrix", @"");
}
- (IBAction)manageTraceLinks:(id)sender {
    __weak typeof(self) weakSelf = self;
    SSManageTraces(self.view.window, [self analysisModels], [self analysisSelection], ^NSString *(NSDictionary *edit) {
        return [weakSelf edit:edit label:@"更改追踪链接"];
    });
}
- (IBAction)manageTableReuse:(id)sender {
    SSManageTableReuse(self.view.window, self.document, self.activeDiagramID ?: @"", self.selectedTable);
}
- (IBAction)modelReport:(id)sender {
    SSShowAnalysis(self.view.window, [self analysisModels], @"modelReport", @"");
}
- (IBAction)runVBScript:(id)sender {
    NSWindow *window = self.view.window;
    if (!window || window.attachedSheet || self.document.model[@"graph"]) return;
    SSRunVBScriptEditor(window, self.document);
}
- (IBAction)listReport:(id)sender {
    SSShowAnalysis(self.view.window, [self analysisModels], @"listReport", @"");
}
- (IBAction)openRepository:(NSMenuItem *)sender {
    BOOL initialize = [sender.representedObject isEqual:@"init"];
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.canChooseDirectories = YES;
    panel.canChooseFiles = NO;
    panel.canCreateDirectories = initialize;
    panel.prompt = initialize ? @"初始化" : @"打开仓库";
    [panel beginSheetModalForWindow:self.view.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSString *path = panel.URL.URLByResolvingSymlinksInPath.path;
        if (initialize) {
            NSError *error = nil;
            NSDictionary *created = SSRun(@{@"command":@"repository", @"repository":@{@"operation":@"init", @"path":path}}, &error);
            if (!created) { SSShowError(self.view.window, error); return; }
        }
        SSShowRepository(self.view.window, self.document, path);
    }];
}
- (IBAction)connectRepository:(id)sender {
    SSConnectRepository(self.view.window, self.document);
}
- (IBAction)editGlossary:(id)sender {
    SSEditGlossary(self.view.window, self.document);
}
- (IBAction)importWorkbook:(id)sender {
    [self chooseFile:@[@"xlsx"] completion:^(NSURL *url) {
        NSError *error = nil;
        NSDictionary *result = SSRun(@{@"command":@"openWorkbook", @"path":url.path}, &error);
        if (!result) { SSShowError(self.view.window, error); return; }
        __weak typeof(self) weakSelf = self;
        SSImportWorkbook(self.view.window, self.document.model, SSArray(result, @"sheets"), ^NSString *(NSDictionary *options) {
            typeof(self) self = weakSelf;
            NSMutableDictionary *mapping = [options mutableCopy];
            mapping[@"diagramID"] = (self.activeWarehouseDiagram ? SSString(self.document.model, @"defaultDiagramID") : self.activeDiagramID) ?: @"";
            NSError *error = nil;
            NSDictionary *imported = SSRun(@{@"command":@"importWorkbook", @"model":self.document.model, @"path":url.path, @"workbookMapping":mapping}, &error);
            if (!imported) return error.localizedDescription;
            [self.document replaceModel:imported[@"model"] actionName:@"导入 Excel"];
            return nil;
        });
    }];
}
- (IBAction)physicalDesign:(NSMenuItem *)sender {
    __weak typeof(self) weakSelf = self;
    SSDesignTables(self.view.window, self.document.model, sender.representedObject, self.selectedTable, ^NSString *(NSDictionary *spec) {
        typeof(self) self = weakSelf;
        NSString *diagramID = self.activeWarehouseDiagram ? SSString(self.document.model, @"defaultDiagramID") : self.activeDiagramID;
        return [self edit:@{@"operation":@"physicalDesign", @"design":spec, @"diagramID":diagramID ?: @""} label:@"物理设计"];
    });
}
- (IBAction)generateWarehouse:(id)sender {
    __weak typeof(self) weakSelf = self;
    SSGenerateWarehouse(self.view.window, self.document.model, self.selectedTable, ^NSString *(NSDictionary *options) {
        typeof(self) self = weakSelf;
        NSString *error = [self edit:@{@"operation":@"generateWarehouse", @"warehouse":options} label:@"生成多维图"];
        if (error) return error;
        for (NSDictionary *object in [SSArray(self.document.model, @"physicalObjects") reverseObjectEnumerator]) {
            if ([object[@"class"] isEqual:@"MultidimensionalDiagram"]) {
                [self switchDiagram:object[@"id"]];
                break;
            }
        }
        return nil;
    });
}
- (IBAction)generateCubeData:(id)sender {
    NSString *diagramID = SSString(self.activeWarehouseDiagram, @"id");
    if (!diagramID.length) {
        for (NSDictionary *object in SSArray(self.document.model, @"physicalObjects")) {
            if ([object[@"class"] isEqual:@"MultidimensionalDiagram"]) {
                diagramID = SSString(object, @"id");
                break;
            }
        }
    }
    if (diagramID.length) SSGenerateCubeData(self.view.window, self.document.model, diagramID);
}
- (IBAction)focusSearch:(id)sender {
    [self.view.window makeFirstResponder:self.search];
    [self.search selectText:nil];
}
- (void)zoomTo:(CGFloat)value {
    self.diagram.zoom = MAX(.18, MIN(2.5, value));
    [self.diagram updateGeometry];
    [self updateZoomLabel];
}
- (void)updateZoomLabel {
    self.zoomLabel.stringValue = [NSString stringWithFormat:@"%.0f%%", self.diagram.zoom*100];
}
- (IBAction)zoomIn:(id)sender { [self zoomTo:self.diagram.zoom*1.15]; }
- (IBAction)zoomOut:(id)sender { [self zoomTo:self.diagram.zoom/1.15]; }
- (IBAction)zoomFit:(id)sender { [self.diagram fit]; [self updateZoomLabel]; }
- (IBAction)delete:(id)sender {
    NSString *kind = self.selectedKind;
    NSString *identifier = self.selectedTable;
    if (self.document.model[@"graph"]) {
        if (!identifier.length) return;
        NSDictionary *object = [self graphObject:identifier];
        NSAlert *alert = [[NSAlert alloc] init];
        alert.messageText = [NSString stringWithFormat:@"移除 %@？", SSGraphName(object)];
        alert.informativeText = @"其下的对象及指向它的模型链接会一并移除。";
        [alert addButtonWithTitle:@"移除"].hasDestructiveAction = YES;
        [alert addButtonWithTitle:@"取消"];
        [alert beginSheetModalForWindow:self.view.window completionHandler:^(NSModalResponse choice) {
            if (choice != NSAlertFirstButtonReturn) return;
            NSString *error = [self edit:@{@"operation":@"deleteGraphObject", @"id":identifier} label:@"移除模型对象"];
            if (error) SSShowError(self.view.window, SSError(error));
        }];
        return;
    }
    if (self.selectedReference.length) {
        kind = @"reference";
        identifier = self.selectedReference;
    }
    if (!identifier.length && self.activeDiagramID.length && SSArray(self.document.model, @"diagrams").count > 1) {
        kind = @"diagram";
        identifier = self.activeDiagramID;
    }
    if (!identifier.length) return;
    NSString *collection = [kind isEqual:@"table"] ? @"tables" : [kind isEqual:@"reference"] ? @"references" : SSPhysicalCollections()[kind];
    NSDictionary *object = SSRow(SSArray(self.document.model, collection), identifier);
    if (!object) return;
    NSString *operation = [@"delete" stringByAppendingString:[kind capitalizedString]];
    if ([kind isEqual:@"advancedObject"]) operation = @"deleteAdvancedObject";
    NSString *label = [@"移除" stringByAppendingString:SSPhysicalLabels()[kind]];
    NSAlert *alert = [[NSAlert alloc] init];
    alert.messageText = [NSString stringWithFormat:@"移除 %@？", [kind isEqual:@"advancedObject"] ? SSGraphName(object) : SSString(object, @"code")];
    if ([kind isEqual:@"table"]) alert.informativeText = @"该表与关联外键将从模型中移除。";
    if ([kind isEqual:@"diagram"]) alert.informativeText = @"图中的对象仍保存在模型里。";
    [alert addButtonWithTitle:@"移除"].hasDestructiveAction = YES;
    [alert addButtonWithTitle:@"取消"].keyEquivalent = @"\e";
    [alert beginSheetModalForWindow:self.view.window completionHandler:^(NSModalResponse response) {
        if (response != NSAlertFirstButtonReturn) return;
        NSString *error = [self edit:@{@"operation":operation, @"id":identifier} label:label];
        if (error) SSShowError(self.view.window, SSError(error));
    }];
}
- (BOOL)validateMenuItem:(NSMenuItem *)item {
    BOOL graph = self.document.model[@"graph"] != nil;
    if (item.action == @selector(runVBScript:)) return !graph && self.view.window.attachedSheet == nil;
    BOOL eam = [SSString(self.document.model[@"graph"], @"kind") isEqual:@"eam"];
    if (item.action == @selector(drawInheritance:)) {
        item.state = [self.diagram.relationshipTool isEqual:@"Inheritance"] ? NSControlStateValueOn : NSControlStateValueOff;
        NSDictionary *model = self.document.model[@"graph"];
        if (![@[@"cdm", @"ldm"] containsObject:SSString(model, @"kind")]) return NO;
        NSSet *visible = [NSSet setWithArray:[SSArray(self.diagram.model, @"tables") valueForKey:@"id"]];
        NSUInteger entities = 0;
        for (NSDictionary *object in SSArray(model, @"objects")) {
            if ([object[@"class"] isEqual:@"Entity"] && [visible containsObject:object[@"id"]] && ++entities == 2) return YES;
        }
        return NO;
    }
    if (item.action == @selector(newInheritance:)) {
        NSDictionary *model = self.document.model[@"graph"];
        if (![@[@"cdm", @"ldm"] containsObject:SSString(model, @"kind")]) return NO;
        return [SSArray(model, @"objects") filteredArrayUsingPredicate:[NSPredicate predicateWithFormat:@"class == 'Entity'"]].count >= 2;
    }
    if (item.action == @selector(drawEAMRelationship:)) return eam && self.diagram.model[@"timeline"] == nil;
    if (item.action == @selector(cancelEAMRelationship:)) return self.diagram.relationshipTool.length > 0;
    if (item.action == @selector(importWorkbook:)) return !graph;
    if (item.action == @selector(convertMappingsToETL:)) {
        if (graph) return NO;
        for (NSDictionary *object in SSArray(self.document.model, @"physicalObjects")) {
            if ([object[@"collection"] isEqual:@"Mappings"] &&
                [@[@"Mapping", @"TableMapping", @"ExternalTableMapping"] containsObject:object[@"class"]]) return YES;
        }
        return NO;
    }
    if (item.action == @selector(newPDMMapping:))
        return !graph && SSArray(self.document.model, @"tables").count > 0;
    if (item.action == @selector(editPDMMapping:)) {
        NSDictionary *mapping = SSRow(SSArray(self.document.model, @"physicalObjects"), self.selectedTable);
        return !graph && [SSString(mapping, @"class") isEqual:@"TableMapping"];
    }
    if (item.action == @selector(manageTableReuse:)) return !graph && !self.activeWarehouseDiagram;
    if (item.action == @selector(testData:) || item.action == @selector(estimateSize:) || item.action == @selector(databaseStatistics:))
        return !graph && SSArray(self.document.model, @"tables").count > 0;
    if (item.action == @selector(physicalDesign:)) return !graph && SSArray(self.document.model, @"tables").count > 0;
    if (item.action == @selector(generateWarehouse:)) return !graph && (SSArray(self.document.model, @"tables").count || SSArray(self.document.model, @"views").count);
    if (item.action == @selector(generateCubeData:)) {
        if (graph) return NO;
        return [SSArray(self.document.model, @"physicalObjects") filteredArrayUsingPredicate:
            [NSPredicate predicateWithFormat:@"class == %@", @"Cube"]].count > 0;
    }
    if (self.activeWarehouseDiagram && (item.action == @selector(makeDefaultDiagram:) || item.action == @selector(toggleSymbol:))) return NO;
    if (item.action == @selector(editDBMS:)) return self.document.model[@"dbms"] != nil;
    if (item.action == @selector(exportBPMN:) || item.action == @selector(exportBPEL:)) return [SSString(self.document.model[@"graph"], @"kind") isEqual:@"bpm"];
    if (item.action == @selector(exportReplicationSQL:) || item.action == @selector(checkReplication:)) return graph && [SSString(self.document.model[@"graph"], @"kind") isEqual:@"dmm"];
    if (item.action == @selector(reverseReplicationSQL:)) return YES;
    if (item.action == @selector(exportXMI:) || item.action == @selector(generateEclipse:) || item.action == @selector(syncJava:))
        return [SSString(self.document.model[@"graph"], @"kind") isEqual:@"oom"];
    if (item.action == @selector(exportSIMUL8:)) return [SSString(self.document.model[@"graph"], @"kind") isEqual:@"bpm"];
    if (item.action == @selector(exportXMLDefinition:) || item.action == @selector(updateXMLDefinition:))
        return [SSString(self.document.model[@"graph"], @"kind") isEqual:@"xsm"];
    if (item.action == @selector(updateXMLDefinitionFromURL:)) return self.canUpdateXMLFromURL;
    if (item.action == @selector(exportPDM:)) return ![SSString(self.document.model[@"graph"], @"kind") isEqual:@"iam"];
    if (item.action == @selector(exportWord:) || item.action == @selector(syncWord:))
        return [SSString(self.document.model[@"graph"], @"kind") isEqual:@"rqm"];
    if (item.action == @selector(importWorkItems:))
        return [SSString(self.document.model[@"graph"], @"kind") isEqual:@"rqm"];
    if (item.action == @selector(updateWorkItem:) || item.action == @selector(showWorkItem:)) {
        NSDictionary *requirement = SSRow(SSArray(self.document.model[@"graph"], @"objects"), self.selectedTable);
        return [SSString(requirement, @"class") isEqual:@"Requirement"] &&
            SSString(requirement[@"attributes"], @"AzureDevOps.URL").length > 0;
    }
    if (item.action == @selector(createWorkItem:)) {
        NSDictionary *requirement = SSRow(SSArray(self.document.model[@"graph"], @"objects"), self.selectedTable);
        return [SSString(requirement, @"class") isEqual:@"Requirement"] &&
            !SSString(requirement[@"attributes"], @"AzureDevOps.ID").length;
    }
    if (item.action == @selector(loadDBMS:)) return !graph;
    if (item.action == @selector(exportDiagram:) || item.action == @selector(printDiagram:)) {
        return SSArray(self.diagram.model, @"tables").count > 0;
    }
    if ([NSStringFromSelector(item.action) isEqual:@"newTable:"]) {
        item.title = graph ? @"新建对象…" : @"新建表…";
        return YES;
    }
    if (item.action == @selector(newFactMeasure:)) return !graph && self.selectedFactID.length > 0;
    if (item.action == @selector(newCubeDimensionAssociation:)) {
        return !graph && [SSArray(self.document.model, @"physicalObjects") filteredArrayUsingPredicate:
            [NSPredicate predicateWithFormat:@"class == %@", @"Cube"]].count > 0;
    }
    if (item.action == @selector(newDimensionHierarchy:)) {
        return !graph && [SSArray(self.document.model, @"physicalObjects") filteredArrayUsingPredicate:
            [NSPredicate predicateWithFormat:@"class == %@", @"Dimension"]].count > 0;
    }
    if ([NSStringFromSelector(item.action) isEqual:@"generateDataModel:"] && graph) {
        return [@[@"cdm", @"ldm"] containsObject:self.document.model[@"graph"][@"kind"]];
    }
    if (graph && [@[@"newReference:", @"newView:", @"newDomain:", @"newAdvancedObject:", @"newPackage:", @"newDiagram:", @"toggleSymbol:",
        @"makeDefaultDiagram:", @"exportSQL:", @"databaseMigration:", @"databaseQuery:"] containsObject:NSStringFromSelector(item.action)]) return NO;
    return YES;
}

- (BOOL)validateToolbarItem:(NSToolbarItem *)item {
    if ([item.itemIdentifier isEqual:SSNewTable]) {
        item.label = item.toolTip = self.document.model[@"graph"] ? @"新建模型对象" : @"新建表";
    }
    if ([item.itemIdentifier isEqual:SSNewReference]) return SSArray(self.document.model, @"tables").count > 0;
    if ([item.itemIdentifier isEqual:SSLayout]) return SSArray(self.diagram.model, @"tables").count > 0;
    if ([item.itemIdentifier isEqual:SSSQL]) return SSArray(self.document.model, @"tables").count || SSArray(self.document.model, @"views").count || SSArray(self.document.model, @"physicalObjects").count;
    return YES;
}
@end
