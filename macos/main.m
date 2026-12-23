#import "Workspace.h"

@interface SSAppDelegate : NSObject <NSApplicationDelegate, NSMenuItemValidation, SSModelPresenter, NSWindowDelegate>
@property NSDocumentController *documents;
@property NSWindow *xmlURLPrompt;
@property NSWindow *xmlURLParent;
@property NSTextField *xmlURLField;
@property NSTextField *xmlURLMessage;
@property (copy) void (^xmlURLCompletion)(NSURL *);
@end

static NSMenuItem *Add(NSMenu *menu, NSString *title, SEL action, NSString *key, id target) {
    NSMenuItem *entry = [[NSMenuItem alloc] initWithTitle:title action:action keyEquivalent:key];
    entry.target = target;
    [menu addItem:entry];
    return entry;
}

static NSMenu *Submenu(NSMenu *root, NSString *label) {
    NSMenuItem *item = Add(root, label, nil, @"", nil);
    NSMenu *menu = [[NSMenu alloc] initWithTitle:label];
    item.submenu = menu;
    return menu;
}

@implementation SSAppDelegate

- (void)applicationWillFinishLaunching:(NSNotification *)note {
    self.documents = NSDocumentController.sharedDocumentController;
    NSMenu *root = [[NSMenu alloc] initWithTitle:@""];
    NSMenu *app = Submenu(root, @"PDMix");
    Add(app, @"关于 PDMix", @selector(orderFrontStandardAboutPanel:), @"", NSApp);
    [app addItem:NSMenuItem.separatorItem];
    Add(app, @"隐藏 PDMix", @selector(hide:), @"h", NSApp);
    Add(app, @"隐藏其他", @selector(hideOtherApplications:), @"h", NSApp).keyEquivalentModifierMask =
        NSEventModifierFlagCommand | NSEventModifierFlagOption;
    Add(app, @"全部显示", @selector(unhideAllApplications:), @"", NSApp);
    [app addItem:NSMenuItem.separatorItem];
    Add(app, @"退出 PDMix", @selector(terminate:), @"q", NSApp);

    NSMenu *file = Submenu(root, @"文件");
    Add(file, @"新建物理数据模型", @selector(newDocument:), @"n", self.documents);
    NSMenu *otherModels = Submenu(file, @"新建其他模型");
    for (NSString *kind in @[@"cdm", @"ldm", @"bpm", @"eam", @"oom", @"dmm", @"rqm", @"fem", @"prj"]) {
        Add(otherModels, SSModelTypes()[kind], @selector(newTypedModel:), @"", self).representedObject = kind;
    }
    NSMenu *xmlModels = Submenu(otherModels, @"XML 模型");
    for (NSString *format in @[@"XSD", @"DTD", @"XDR"]) {
        Add(xmlModels, format, @selector(newXMLModel:), @"", self).representedObject = format.lowercaseString;
    }
    Add(file, @"打开…", @selector(openDocument:), @"o", self);
    Add(file, @"打开示例模型", @selector(openDemo:), @"", self);
    Add(file, @"导入 BPMN 2.0…", @selector(importBPMN:), @"", self);
    Add(file, @"导入 WS-BPEL 2.0…", @selector(importBPEL:), @"", self);
    NSMenu *umlImport = Submenu(file, @"导入 UML 模型");
    Add(umlImport, @"UML XMI…", @selector(importXMI:), @"", self);
    Add(umlImport, @"Rational Rose…", @selector(importRose:), @"", self);
    Add(file, @"导入 SIMUL8 XS8…", @selector(importSIMUL8:), @"", self);
    Add(file, @"导入 XML 定义…", @selector(importXMLDefinition:), @"", self);
    Add(file, @"从 URL 导入 XSD…", @selector(importXMLDefinitionURL:), @"", self);
    NSMenu *updateXML = Submenu(file, @"从 XML 定义更新当前模型");
    Add(updateXML, @"选择 XSD、DTD 或 XDR 文件…", @selector(updateXMLDefinition:), @"", nil);
    Add(updateXML, @"输入 XSD URL…", @selector(updateXMLDefinitionFromURL:), @"", nil);
    NSMenu *erwin = Submenu(file, @"从 ERwin 迁移");
    Add(erwin, @"导入模型…", @selector(importERwin:), @"", self).representedObject = @NO;
    Add(erwin, @"批量迁移…", @selector(importERwin:), @"", self).representedObject = @YES;
    NSMenu *visioImport = Submenu(file, @"从 Visio 导入");
    for (NSArray *option in @[@[@"", @"识别图形模板…"], @[@"flowchart", @"流程图…"], @[@"dataflow", @"数据流图…"], @[@"organization", @"组织结构图…"]]) {
        Add(visioImport, option[1], @selector(importVisio:), @"", self).representedObject = option[0];
    }
    NSMenu *wordImport = Submenu(file, @"从 Word 导入需求");
    Add(wordImport, @"导入标题和表格…", @selector(importWord:), @"", self).representedObject = @"both";
    Add(wordImport, @"导入标题…", @selector(importWord:), @"", self).representedObject = @"headings";
    Add(wordImport, @"导入表格…", @selector(importWord:), @"", self).representedObject = @"tables";
    Add(file, @"从 Excel 导入表或字段…", @selector(importWorkbook:), @"", nil);
    NSMenu *java = Submenu(file, @"Java 与 Eclipse");
    Add(java, @"从 Java 源码新建模型…", @selector(importJava:), @"", self);
    Add(java, @"从 Java 源码更新当前模型…", @selector(syncJava:), @"", nil);
    Add(java, @"生成 Eclipse 项目…", @selector(generateEclipse:), @"", nil);
    [file addItem:NSMenuItem.separatorItem];
    Add(file, @"关闭窗口", @selector(performClose:), @"w", nil);
    Add(file, @"保存", @selector(saveDocument:), @"s", nil);
    Add(file, @"复制文档", @selector(duplicateDocument:), @"", nil);
    [file addItem:NSMenuItem.separatorItem];
    Add(file, @"生成 SQL…", @selector(exportSQL:), @"e", nil);
    NSMenu *replication = Submenu(file, @"Replication Server");
    Add(replication, @"导出 Replication Server 脚本…", @selector(exportReplicationSQL:), @"", nil);
    Add(replication, @"从 Replication Server 脚本逆向…", @selector(reverseReplicationSQL:), @"", nil);
    Add(replication, @"检查复制模型…", @selector(checkReplication:), @"", nil);
    Add(file, @"导出 PowerDesigner XML…", @selector(exportPDM:), @"", nil);
    Add(file, @"导出 BPMN 2.0…", @selector(exportBPMN:), @"", nil);
    Add(file, @"导出 WS-BPEL 2.0…", @selector(exportBPEL:), @"", nil);
    Add(file, @"导出 UML XMI…", @selector(exportXMI:), @"", nil);
    Add(file, @"导出 SIMUL8 XS8…", @selector(exportSIMUL8:), @"", nil);
    Add(file, @"生成 XML 定义…", @selector(exportXMLDefinition:), @"", nil);
    NSMenu *wordExport = Submenu(file, @"导出需求为 Word");
    Add(wordExport, @"按标题导出…", @selector(exportWord:), @"", nil).representedObject = @"headings";
    Add(wordExport, @"按表格导出…", @selector(exportWord:), @"", nil).representedObject = @"tables";
    Add(wordExport, @"从带书签的 Word 更新需求…", @selector(syncWord:), @"", nil);
    Add(file, @"导出当前图…", @selector(exportDiagram:), @"", nil);
    NSMenu *workItems = Submenu(file, @"Azure DevOps 工作项");
    Add(workItems, @"导入工作项到当前需求模型…", @selector(importWorkItems:), @"", nil);
    Add(workItems, @"从所选需求创建工作项…", @selector(createWorkItem:), @"", nil);
    Add(workItems, @"更新所选需求关联的工作项…", @selector(updateWorkItem:), @"", nil);
    Add(workItems, @"在浏览器打开关联工作项", @selector(showWorkItem:), @"", nil);
    Add(file, @"打印当前图…", @selector(printDiagram:), @"p", nil);

    NSMenu *edit = Submenu(root, @"编辑");
    Add(edit, @"撤销", @selector(undo:), @"z", nil);
    Add(edit, @"重做", @selector(redo:), @"Z", nil);
    [edit addItem:NSMenuItem.separatorItem];
    Add(edit, @"剪切", @selector(cut:), @"x", nil);
    Add(edit, @"拷贝", @selector(copy:), @"c", nil);
    Add(edit, @"粘贴", @selector(paste:), @"v", nil);
    Add(edit, @"全选", @selector(selectAll:), @"a", nil);
    [edit addItem:NSMenuItem.separatorItem];
    Add(edit, @"搜索模型对象", @selector(focusSearch:), @"f", nil);

    NSMenu *model = Submenu(root, @"模型");
    Add(model, @"新建表…", @selector(newTable:), @"t", nil);
    Add(model, @"新建外键…", @selector(newReference:), @"l", nil);
    Add(model, @"新建视图…", @selector(newView:), @"", nil);
    Add(model, @"新建域…", @selector(newDomain:), @"", nil);
    Add(model, @"新建物理对象…", @selector(newAdvancedObject:), @"", nil);
    Add(model, @"新建包…", @selector(newPackage:), @"", nil);
    Add(model, @"新建物理图…", @selector(newDiagram:), @"", nil);
    Add(model, @"新建继承…", @selector(newInheritance:), @"", nil);
    Add(model, @"绘制继承", @selector(drawInheritance:), @"", nil);
    Add(model, @"编辑所选对象…", @selector(editSelected:), @"", nil);
    Add(model, @"移除所选对象…", @selector(delete:), @"", nil);
    [model addItem:NSMenuItem.separatorItem];
    Add(model, @"模型设置…", @selector(modelSettings:), @"", nil);
    Add(model, @"检查模型…", @selector(checkModel:), @"", nil);
    Add(model, @"企业术语表…", @selector(editGlossary:), @"", nil);
    Add(model, @"表快捷方式与副本…", @selector(manageTableReuse:), @"", nil);
    NSMenu *eamRelationships = Submenu(model, @"EAM 关系工具");
    Add(eamRelationships, @"绘制影响关系", @selector(drawEAMRelationship:), @"", nil).representedObject = @"Impact";
    Add(eamRelationships, @"绘制目标达成关系", @selector(drawEAMRelationship:), @"", nil).representedObject = @"Fulfillment";
    Add(eamRelationships, @"绘制角色关联", @selector(drawEAMRelationship:), @"", nil).representedObject = @"RoleAssociation";
    [eamRelationships addItem:NSMenuItem.separatorItem];
    Add(eamRelationships, @"停止绘制关系", @selector(cancelEAMRelationship:), @"", nil);

    Add(model, @"生成数据模型…", @selector(generateDataModel:), @"", nil);
    Add(model, @"新建 PDM 表映射…", @selector(newPDMMapping:), @"", nil);
    Add(model, @"编辑所选 PDM 表映射…", @selector(editPDMMapping:), @"", nil);
    Add(model, @"从 PDM 映射转换 ETL…", @selector(convertMappingsToETL:), @"", nil);
    Add(model, @"比较与合并模型…", @selector(compareModel:), @"", nil);
    NSMenu *design = Submenu(model, @"物理设计");
    Add(design, @"水平拆分…", @selector(physicalDesign:), @"", nil).representedObject = @"horizontal";
    Add(design, @"垂直拆分…", @selector(physicalDesign:), @"", nil).representedObject = @"vertical";
    Add(design, @"合并关联表…", @selector(physicalDesign:), @"", nil).representedObject = @"collapse";
    Add(design, @"冗余字段…", @selector(physicalDesign:), @"", nil).representedObject = @"replicate";
    Add(model, @"从物理模型生成多维图…", @selector(generateWarehouse:), @"", nil);
    Add(model, @"新建事实度量…", @selector(newFactMeasure:), @"", nil);
    Add(model, @"新建维度层级…", @selector(newDimensionHierarchy:), @"", nil);
    Add(model, @"新建 Cube 维度关联…", @selector(newCubeDimensionAssociation:), @"", nil);

    NSMenu *database = Submenu(root, @"数据库");
    Add(database, @"生成 SQL…", @selector(exportSQL:), @"", nil);
    Add(database, @"生成 Cube 数据…", @selector(generateCubeData:), @"", nil);
    Add(database, @"SQLite 变更脚本…", @selector(databaseMigration:), @"", nil);
    Add(database, @"SQLite 数据浏览…", @selector(databaseQuery:), @"", nil);
    Add(database, @"读取 SQLite 列统计…", @selector(databaseStatistics:), @"", nil);
    Add(database, @"生成测试数据…", @selector(testData:), @"", nil);
    Add(database, @"估算数据库容量…", @selector(estimateSize:), @"", nil);
    Add(database, @"连接 JDBC 数据库…", @selector(openJDBC:), @"", nil);
    Add(database, @"载入 XDB 方言定义…", @selector(loadDBMS:), @"", nil);
    Add(database, @"编辑当前 XDB 定义…", @selector(editDBMS:), @"", nil);

    NSMenu *analysis = Submenu(root, @"分析");
    Add(analysis, @"影响与血缘…", @selector(traceDependencies:), @"", nil);
    Add(analysis, @"依赖矩阵…", @selector(dependencyMatrix:), @"", nil);
    Add(analysis, @"管理追踪链接…", @selector(manageTraceLinks:), @"", nil);
    [analysis addItem:NSMenuItem.separatorItem];
    Add(analysis, @"模型报告…", @selector(modelReport:), @"", nil);
    Add(analysis, @"列表报告…", @selector(listReport:), @"", nil);

    NSMenu *tools = Submenu(root, @"工具");
    NSMenu *commands = Submenu(tools, @"执行命令");
    Add(commands, @"编辑/运行脚本…", @selector(runVBScript:), @"", nil);

    NSMenu *repository = Submenu(root, @"仓库");
    Add(repository, @"打开本地仓库…", @selector(openRepository:), @"", nil).representedObject = @"open";
    Add(repository, @"初始化本地仓库…", @selector(openRepository:), @"", nil).representedObject = @"init";
    Add(repository, @"连接远程仓库…", @selector(connectRepository:), @"", nil);

    NSMenu *view = Submenu(root, @"显示");
    Add(view, @"显示或隐藏侧边栏", @selector(toggleSidebar:), @"", nil);
    Add(view, @"显示或隐藏检查器", @selector(toggleInspector:), @"", nil);
    Add(view, @"自定工具栏…", @selector(runToolbarCustomizationPalette:), @"", nil);
    [view addItem:NSMenuItem.separatorItem];
    Add(view, @"放大", @selector(zoomIn:), @"=", nil);
    Add(view, @"缩小", @selector(zoomOut:), @"-", nil);
    Add(view, @"适合窗口", @selector(zoomFit:), @"0", nil);
    Add(view, @"自动布局", @selector(layoutTables:), @"", nil);
    Add(view, @"设为默认图", @selector(makeDefaultDiagram:), @"", nil);
    Add(view, @"在当前图中显示或隐藏所选符号", @selector(toggleSymbol:), @"", nil);

    NSMenu *windows = Submenu(root, @"窗口");
    Add(windows, @"最小化", @selector(performMiniaturize:), @"m", nil);
    Add(windows, @"前置全部窗口", @selector(arrangeInFront:), @"", NSApp);
    NSApp.windowsMenu = windows;
    NSApp.mainMenu = root;
}

- (BOOL)applicationShouldOpenUntitledFile:(NSApplication *)sender {
    [self openDemo:nil];
    return NO;
}

- (void)newTypedModel:(NSMenuItem *)sender {
    NSError *error = nil;
    NSDictionary *result = SSRun(@{@"command":@"new", @"value":sender.representedObject}, &error);
    if (result) [self presentModel:result[@"model"]];
    else SSShowError(NSApp.keyWindow, error);
}

- (void)newXMLModel:(NSMenuItem *)sender {
    NSError *error = nil;
    NSDictionary *result = SSRun(@{@"command":@"new", @"value":@"xsm", @"dialect":sender.representedObject ?: @"xsd"}, &error);
    if (result) [self presentModel:result[@"model"]];
    else SSShowError(NSApp.keyWindow, error);
}

- (void)openDemo:(id)sender {
    NSDictionary *model = SSRun(@{@"command":@"demo"}, nil)[@"model"];
    if (model) [self presentModel:model];
}

- (SSDocument *)presentModel:(NSDictionary *)model {
    SSDocument *document = [[SSDocument alloc] init];
    document.fileType = SSModelType;
    document.model = model;
    [self.documents addDocument:document];
    [document makeWindowControllers];
    [document showWindows];
    return document;
}

- (void)openDocument:(id)sender {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.canChooseDirectories = NO;
    panel.allowsMultipleSelection = YES;
    NSMutableArray *types = [NSMutableArray array];
    for (NSString *ext in [@[@"schema", @"sqlite", @"sqlite3", @"db", @"sql", @"txt", @"bpmn", @"bpmn2", @"bpel", @"wsbpel", @"docx", @"xsd", @"dtd", @"xdr", @"vsdx", @"vdx", @"xmi", @"uml", @"mdl", @"xs8", @"erx"] arrayByAddingObjectsFromArray:SSModelTypes().allKeys]) {
        UTType *type = [UTType typeWithFilenameExtension:ext];
        if (type) [types addObject:type];
    }
    panel.allowedContentTypes = types;
    panel.message = @"打开 PowerDesigner 模型、XML 定义、SQL 脚本（.sql、.txt）或 SQLite 数据库。";
    NSPopUpButton *dialects = [[NSPopUpButton alloc] initWithFrame:NSZeroRect pullsDown:NO];
    [dialects addItemWithTitle:@"自动识别"];
    for (NSArray<NSString *> *entry in SSDialects()) {
        [dialects addItemWithTitle:entry[1]];
        dialects.lastItem.representedObject = entry[0];
    }
    dialects.accessibilityLabel = @"SQL 脚本方言";
    NSStackView *options = SSStack(@[SSLabelField(@"SQL 脚本方言", 13, NSFontWeightRegular, NSColor.labelColor), dialects],
        NSUserInterfaceLayoutOrientationHorizontal, 8);
    options.edgeInsets = NSEdgeInsetsMake(8, 10, 8, 10);
    options.frame = (NSRect){NSZeroPoint, options.fittingSize};
    panel.accessoryView = options;
    panel.accessoryViewDisclosed = YES;
    [panel beginWithCompletionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSString *dialect = dialects.selectedItem.representedObject ?: @"";
        for (NSURL *url in panel.URLs) [self openURL:url sqlDialect:dialect];
    }];
}

- (void)application:(NSApplication *)application openURLs:(NSArray<NSURL *> *)urls {
    for (NSURL *url in urls) [self openURL:url];
}

- (void)importBPMN:(id)sender {
    [self importExchange:@"openBPMN" value:@"" types:@[[UTType typeWithFilenameExtension:@"bpmn"] ?: UTTypeXML,
        [UTType typeWithFilenameExtension:@"bpmn2"] ?: UTTypeXML, UTTypeXML]];
}
- (void)importBPEL:(id)sender {
    [self importExchange:@"openBPEL" value:@"" types:@[[UTType typeWithFilenameExtension:@"bpel"] ?: UTTypeXML,
        [UTType typeWithFilenameExtension:@"wsbpel"] ?: UTTypeXML, UTTypeXML]];
}
- (void)importXMI:(id)sender {
    [self importExchange:@"openXMI" value:@"" types:@[[UTType typeWithFilenameExtension:@"xmi"] ?: UTTypeXML,
        [UTType typeWithFilenameExtension:@"uml"] ?: UTTypeXML, UTTypeXML]];
}
- (void)importRose:(id)sender {
    [self importExchange:@"open" value:@"" types:@[[UTType typeWithFilenameExtension:@"mdl"] ?: UTTypeData]];
}
- (void)importSIMUL8:(id)sender {
    [self importExchange:@"open" value:@"" types:@[[UTType typeWithFilenameExtension:@"xs8"] ?: UTTypeXML]];
}
- (void)importJava:(id)sender {
    SSChooseJavaSource(NSApp.keyWindow, ^(NSURL *directory, NSString *jdk) {
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            NSError *error = nil;
            NSDictionary *result = SSRun(@{@"command":@"reverseJava", @"path":directory.path, @"value":jdk}, &error);
            dispatch_async(dispatch_get_main_queue(), ^{
                if (result) [self presentModel:result[@"model"]];
                else SSShowError(NSApp.keyWindow, error);
            });
        });
    });
}
- (void)importWord:(NSMenuItem *)sender {
    [self importExchange:@"openWord" value:sender.representedObject types:@[[UTType typeWithFilenameExtension:@"docx"] ?: UTTypeData]];
}
- (void)importXMLDefinition:(id)sender {
    NSMutableArray<UTType *> *types = [NSMutableArray array];
    for (NSString *extension in @[@"xsd", @"dtd", @"xdr"]) {
        UTType *type = [UTType typeWithFilenameExtension:extension];
        if (type) [types addObject:type];
    }
    [self importExchange:@"openXMLDefinition" value:@"" types:types];
}
- (void)importXMLDefinitionURL:(id)sender {
	NSWindow *parent = nil;
	if ([sender isKindOfClass:NSMenuItem.class] && [((NSMenuItem *)sender).representedObject isKindOfClass:NSWindow.class]) {
		parent = ((NSMenuItem *)sender).representedObject;
	}
	if (!parent) parent = NSApp.keyWindow ?: NSApp.mainWindow;
    [self chooseXSDURLInWindow:parent updating:NO completion:^(NSURL *url) {
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            NSError *error = nil;
            NSDictionary *result = SSRun(@{@"command":@"openXMLDefinition", @"path":url.absoluteString}, &error);
            dispatch_async(dispatch_get_main_queue(), ^{
                if (result) [self presentExchange:result source:url];
                else SSShowError(NSApp.keyWindow ?: parent, error);
            });
        });
    }];
}
- (void)chooseXSDURLInWindow:(NSWindow *)parent updating:(BOOL)updating completion:(void (^)(NSURL *))completion {
	if (self.xmlURLPrompt) return;
	NSRect frame = NSMakeRect(0, 0, 520, 244);
	NSWindow *prompt = [[NSWindow alloc] initWithContentRect:frame
		styleMask:NSWindowStyleMaskTitled | (parent ? 0 : NSWindowStyleMaskClosable)
		backing:NSBackingStoreBuffered defer:NO];
	prompt.title = updating ? @"从 URL 更新 XSD" : @"从 URL 导入 XSD";
	prompt.delegate = self;
	NSView *body = [[NSView alloc] initWithFrame:frame];
	prompt.contentView = body;
	NSTextField *heading = SSLabelField(updating ? @"从远程 XML Schema 更新" : @"导入远程 XML Schema", 19, NSFontWeightSemibold, NSColor.labelColor);
	NSTextField *detail = [NSTextField wrappingLabelWithString:@"输入 HTTP 或 HTTPS 地址。关联的 include 和 import 模式也会尝试载入。"];
	detail.font = [NSFont systemFontOfSize:13];
	detail.textColor = NSColor.secondaryLabelColor;
	self.xmlURLField = [[NSTextField alloc] init];
	self.xmlURLField.placeholderString = @"https://example.com/schema.xsd";
	self.xmlURLField.accessibilityLabel = @"XSD URL";
	self.xmlURLMessage = [NSTextField wrappingLabelWithString:@""];
	self.xmlURLMessage.font = [NSFont systemFontOfSize:12];
	self.xmlURLMessage.textColor = NSColor.systemRedColor;
	self.xmlURLMessage.hidden = YES;
	NSButton *cancel = SSButton(@"取消", nil, self, @selector(cancelXMLURLImport:));
	cancel.keyEquivalent = @"\e";
	NSButton *import = SSButton(updating ? @"比较" : @"导入", nil, self, @selector(submitXMLURLImport:));
	import.keyEquivalent = @"\r";
	NSView *spacer = [[NSView alloc] init];
	[spacer setContentHuggingPriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
	NSStackView *buttons = SSStack(@[spacer, cancel, import], NSUserInterfaceLayoutOrientationHorizontal, 9);
	for (NSView *view in @[heading, detail, self.xmlURLField, self.xmlURLMessage, buttons]) {
		view.translatesAutoresizingMaskIntoConstraints = NO;
		[body addSubview:view];
	}
	[NSLayoutConstraint activateConstraints:@[
		[heading.topAnchor constraintEqualToAnchor:body.topAnchor constant:23],
		[heading.leadingAnchor constraintEqualToAnchor:body.leadingAnchor constant:24],
		[heading.trailingAnchor constraintEqualToAnchor:body.trailingAnchor constant:-24],
		[detail.topAnchor constraintEqualToAnchor:heading.bottomAnchor constant:8],
		[detail.leadingAnchor constraintEqualToAnchor:heading.leadingAnchor],
		[detail.trailingAnchor constraintEqualToAnchor:heading.trailingAnchor],
		[self.xmlURLField.topAnchor constraintEqualToAnchor:detail.bottomAnchor constant:17],
		[self.xmlURLField.leadingAnchor constraintEqualToAnchor:heading.leadingAnchor],
		[self.xmlURLField.trailingAnchor constraintEqualToAnchor:heading.trailingAnchor],
		[self.xmlURLMessage.topAnchor constraintEqualToAnchor:self.xmlURLField.bottomAnchor constant:6],
		[self.xmlURLMessage.leadingAnchor constraintEqualToAnchor:heading.leadingAnchor],
		[self.xmlURLMessage.trailingAnchor constraintEqualToAnchor:heading.trailingAnchor],
		[buttons.leadingAnchor constraintEqualToAnchor:heading.leadingAnchor],
		[buttons.trailingAnchor constraintEqualToAnchor:heading.trailingAnchor],
		[buttons.bottomAnchor constraintEqualToAnchor:body.bottomAnchor constant:-18],
	]];
	self.xmlURLPrompt = prompt;
	self.xmlURLParent = parent;
	self.xmlURLCompletion = completion;
	if (parent) [parent beginSheet:prompt completionHandler:^(__unused NSModalResponse response) { [self clearXMLURLPrompt]; }];
	else {
		[prompt center];
		[prompt makeKeyAndOrderFront:nil];
	}
	[self.xmlURLField becomeFirstResponder];
}
- (void)cancelXMLURLImport:(id)sender {
	NSWindow *prompt = self.xmlURLPrompt;
	if (self.xmlURLParent) [self.xmlURLParent endSheet:prompt returnCode:NSModalResponseCancel];
	else [prompt close];
}
- (void)submitXMLURLImport:(id)sender {
	NSString *value = [self.xmlURLField.stringValue stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
	NSURLComponents *components = [NSURLComponents componentsWithString:value];
	NSString *scheme = components.scheme.lowercaseString;
	NSURL *url = components.URL;
	if (!url || !components.host.length || ![@[@"http", @"https"] containsObject:scheme] || components.user || components.password) {
		self.xmlURLMessage.stringValue = @"请输入有效的 HTTP 或 HTTPS XSD 地址。";
		self.xmlURLMessage.hidden = NO;
		return;
	}
	NSWindow *prompt = self.xmlURLPrompt;
	NSWindow *parent = self.xmlURLParent;
	void (^completion)(NSURL *) = self.xmlURLCompletion;
	if (parent) [parent endSheet:prompt returnCode:NSModalResponseOK];
	else [prompt close];
	[self clearXMLURLPrompt];
	if (completion) completion(url);
}
- (void)clearXMLURLPrompt {
	self.xmlURLPrompt = nil;
	self.xmlURLParent = nil;
	self.xmlURLField = nil;
	self.xmlURLMessage = nil;
	self.xmlURLCompletion = nil;
}
- (void)windowWillClose:(NSNotification *)notification {
	if (notification.object == self.xmlURLPrompt && !self.xmlURLParent) [self clearXMLURLPrompt];
}
- (void)importERwin:(NSMenuItem *)sender {
    BOOL batch = [sender.representedObject boolValue];
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.allowedContentTypes = @[UTTypeXML, [UTType typeWithFilenameExtension:@"erx"] ?: UTTypeXML];
    panel.canChooseDirectories = batch;
    panel.allowsMultipleSelection = batch;
    panel.prompt = batch ? @"选择来源" : @"导入";
    panel.message = @"选择从 ERwin 保存的标准 XML。";
    NSPopUpButton *kinds = [[NSPopUpButton alloc] initWithFrame:NSZeroRect pullsDown:NO];
    [kinds addItemsWithTitles:@[@"自动选择", @"全部可用类型", @"概念数据模型 (CDM)", @"逻辑数据模型 (LDM)", @"物理数据模型 (PDM)"]];
    kinds.accessibilityLabel = @"目标模型类型";
    NSPopUpButton *dialects = [[NSPopUpButton alloc] initWithFrame:NSZeroRect pullsDown:NO];
    [dialects addItemWithTitle:@"自动识别数据库"];
    for (NSArray *entry in SSDialects()) {
        [dialects addItemWithTitle:entry[1]];
        dialects.lastItem.representedObject = entry[0];
    }
    dialects.accessibilityLabel = @"目标数据库";
    NSButton *merge = [NSButton checkboxWithTitle:@"合并概念模型中相同的数据项" target:nil action:nil];
    NSStackView *options = SSStack(@[kinds, dialects, merge], NSUserInterfaceLayoutOrientationVertical, 8);
    options.alignment = NSLayoutAttributeLeading;
    options.edgeInsets = NSEdgeInsetsMake(8, 10, 8, 10);
    options.frame = (NSRect){NSZeroPoint, options.fittingSize};
    panel.accessoryView = options;
    panel.accessoryViewDisclosed = YES;
    [panel beginWithCompletionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSArray *codes = @[@"", @"all", @"cdm", @"ldm", @"pdm"];
        NSString *kind = codes[kinds.indexOfSelectedItem];
        NSDictionary *settings = @{@"kinds":kind.length ? @[kind] : @[], @"mergeItems":@(merge.state == NSControlStateValueOn),
            @"dialect":dialects.selectedItem.representedObject ?: @""};
        if (batch) {
            [self chooseERwinDestination:[panel.URLs valueForKey:@"path"] settings:settings];
            return;
        }
        NSURL *url = panel.URL;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            NSError *error = nil;
            NSDictionary *result = SSRun(@{@"command":@"openERwin", @"path":url.path, @"erwin":settings}, &error);
            dispatch_async(dispatch_get_main_queue(), ^{
                if (result) [self presentExchange:result source:url];
                else SSShowError(NSApp.keyWindow, error);
            });
        });
    }];
}
- (void)chooseERwinDestination:(NSArray<NSString *> *)paths settings:(NSDictionary *)settings {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.canChooseFiles = NO;
    panel.canChooseDirectories = YES;
    panel.canCreateDirectories = YES;
    panel.prompt = @"迁移";
    panel.message = @"选择存放迁移后模型的文件夹。";
    [panel beginWithCompletionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSURL *directory = panel.URL;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            NSError *error = nil;
            NSDictionary *result = SSRun(@{@"command":@"batchERwin", @"paths":paths, @"path":directory.path, @"erwin":settings}, &error);
            dispatch_async(dispatch_get_main_queue(), ^{
                if (!result) {
                    SSShowError(NSApp.keyWindow, error);
                    return;
                }
                NSAlert *summary = [[NSAlert alloc] init];
                NSUInteger count = SSArray(result, @"paths").count;
                summary.messageText = [NSString stringWithFormat:@"已迁移 %lu 份模型", (unsigned long)count];
                NSUInteger warnings = SSArray(result, @"warnings").count;
                summary.informativeText = warnings ? [NSString stringWithFormat:@"%@\n%lu 条导入说明可在模型检查器查看。", directory.path, (unsigned long)warnings] : directory.path;
                [summary addButtonWithTitle:@"在访达显示"];
                [summary addButtonWithTitle:@"完成"];
                if ([summary runModal] == NSAlertFirstButtonReturn) [NSWorkspace.sharedWorkspace openURL:directory];
            });
        });
    }];
}
- (void)importVisio:(NSMenuItem *)sender {
    NSMutableArray<UTType *> *types = [NSMutableArray array];
    for (NSString *extension in @[@"vsdx", @"vdx"]) {
        UTType *type = [UTType typeWithFilenameExtension:extension];
        if (type) [types addObject:type];
    }
    [self importExchange:@"openVisio" value:sender.representedObject types:types];
}
- (void)importExchange:(NSString *)command value:(NSString *)value types:(NSArray<UTType *> *)types {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.allowedContentTypes = types;
    [panel beginWithCompletionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSURL *url = panel.URL;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            NSError *error = nil;
            NSDictionary *result = SSRun(@{@"command":command, @"value":value ?: @"", @"path":url.path}, &error);
            dispatch_async(dispatch_get_main_queue(), ^{
                if (result) [self presentExchange:result source:url];
                else SSShowError(NSApp.keyWindow, error);
            });
        });
    }];
}

- (void)presentExchange:(NSDictionary *)result source:(NSURL *)url {
    for (NSDictionary *model in SSArray(result, @"relatedModels")) [self presentModel:model];
    SSDocument *document = [self presentModel:result[@"model"]];
    document.importURL = url;
}

- (void)openURL:(NSURL *)url {
    [self openURL:url sqlDialect:@""];
}

- (void)openURL:(NSURL *)url sqlDialect:(NSString *)dialect {
    NSString *ext = url.pathExtension.lowercaseString;
    if (url.isFileURL && [ext isEqualToString:@"schema"]) {
        [self.documents openDocumentWithContentsOfURL:url display:YES
            completionHandler:^(__unused NSDocument *document, __unused BOOL wasOpen, NSError *error) {
                if (error) SSShowError(NSApp.keyWindow, error);
            }];
        return;
    }
    NSString *command = [@[@"xsd", @"dtd", @"xdr"] containsObject:ext] ? @"openXMLDefinition" :
        ([@[@"bpel", @"wsbpel"] containsObject:ext] ? @"openBPEL" : @"open");
    if (url.isFileURL && dialect.length && [@[@"sql", @"txt"] containsObject:ext]) command = @"importSQL";
    NSString *path = url.isFileURL ? url.path : url.absoluteString;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0), ^{
        NSError *error = nil;
        NSDictionary *result = SSRun(@{@"command":command, @"path":path, @"dialect":dialect}, &error);
        dispatch_async(dispatch_get_main_queue(), ^{
            if (result) [self presentExchange:result source:url];
            else SSShowError(NSApp.keyWindow,error);
        });
    });
}

- (BOOL)validateMenuItem:(NSMenuItem *)item { return YES; }
@end

int main(int argc, const char *argv[]) {
    @autoreleasepool {
        NSApplication *app = NSApplication.sharedApplication;
        SSAppDelegate *delegate = [[SSAppDelegate alloc] init];
        app.delegate = delegate;
        [app setActivationPolicy:NSApplicationActivationPolicyRegular];
        [app run];
    }
    return 0;
}
