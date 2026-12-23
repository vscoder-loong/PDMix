#import "Editors.h"
#import "Diagram.h"
#import "Workspace.h"
#import <CoreFoundation/CoreFoundation.h>
#import <objc/runtime.h>

static const void *SSEditSheetAssociationKey = &SSEditSheetAssociationKey;

static NSTextField *Entry(NSString *value, NSString *placeholder) {
    NSTextField *field = [NSTextField textFieldWithString:value ?: @""];
    field.placeholderString = placeholder;
    field.font = [NSFont systemFontOfSize:13];
    return field;
}

static NSView *FormRow(NSString *label, NSView *view) {
    NSTextField *title = SSLabelField(label, 12, NSFontWeightMedium, NSColor.secondaryLabelColor);
    [title.widthAnchor constraintEqualToConstant:93].active = YES;
    if ([view isKindOfClass:NSControl.class]) [view setAccessibilityLabel:label];
    [view setContentHuggingPriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
    return SSStack(@[title, view], NSUserInterfaceLayoutOrientationHorizontal, 12);
}

static NSView *FlexibleSpacer(void) {
    NSView *space = [[NSView alloc] init];
    [space setContentHuggingPriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
    return space;
}

static void FillChoices(NSPopUpButton *popup, NSArray<NSArray<NSString *> *> *items, NSString *selection) {
    [popup removeAllItems];
    for (NSArray *item in items) {
        NSMenuItem *entry = [[NSMenuItem alloc] initWithTitle:item[1] action:nil keyEquivalent:@""];
        entry.representedObject = item[0];
        [popup.menu addItem:entry];
        if ([item[0] isEqualToString:selection]) [popup selectItem:entry];
    }
    if (popup.indexOfSelectedItem < 0 && popup.numberOfItems) [popup selectItemAtIndex:0];
}

static NSPopUpButton *Choices(NSArray<NSArray<NSString *> *> *items, NSString *selection) {
    NSPopUpButton *popup = [[NSPopUpButton alloc] initWithFrame:NSZeroRect pullsDown:NO];
    FillChoices(popup, items, selection);
    return popup;
}

static NSPopUpButton *PackageChoices(NSDictionary *model, NSString *selected, NSString *exclude) {
    NSMutableArray *choices = [NSMutableArray arrayWithObject:@[@"", @"模型根目录"]];
    for (NSDictionary *p in SSArray(model, @"packages")) {
        if ([p[@"id"] isEqual:exclude]) continue;
        NSMutableArray *path = [NSMutableArray arrayWithObject:SSString(p, @"name")];
        NSDictionary *ancestor = SSRow(SSArray(model, @"packages"), SSString(p, @"parentID"));
        BOOL descendant = NO;
        for (NSUInteger depth = 0; ancestor && depth < 24; depth++) {
            if ([ancestor[@"id"] isEqual:exclude]) { descendant = YES; break; }
            [path insertObject:SSString(ancestor, @"name") atIndex:0];
            ancestor = SSRow(SSArray(model, @"packages"), SSString(ancestor, @"parentID"));
        }
        if (!descendant) [choices addObject:@[p[@"id"], [path componentsJoinedByString:@" / "]]];
    }
    return Choices(choices, selected);
}

static NSString *Choice(NSPopUpButton *popup) {
    return popup.selectedItem.representedObject ?: @"";
}

static NSString *Trim(NSString *s) {
    return [s stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
}

static BOOL ExpressionContainsIdentifier(NSString *expression, NSString *identifier) {
	if (!expression.length || !identifier.length) return NO;
	NSString *escaped = [NSRegularExpression escapedPatternForString:identifier];
	NSString *pattern = [NSString stringWithFormat:@"(?<![A-Za-z0-9_])%@%@", escaped, @"(?![A-Za-z0-9_])"];
	NSError *error = nil;
	NSRegularExpression *regex = [NSRegularExpression regularExpressionWithPattern:pattern
		options:NSRegularExpressionCaseInsensitive error:&error];
	return regex && [regex numberOfMatchesInString:expression options:0 range:NSMakeRange(0, expression.length)] > 0;
}

static NSArray<NSString *> *GlossaryCompletions(NSDictionary *glossary, NSTextView *editor, NSRange range) {
    if (!glossary || range.location > editor.string.length || range.length > editor.string.length-range.location) return @[];
    NSDictionary *result = SSRun(@{@"command":@"suggestTerms", @"glossary":glossary, @"value":[editor.string substringWithRange:range]}, nil);
    NSMutableArray *names = [NSMutableArray array];
    for (NSDictionary *term in SSArray(result, @"terms")) [names addObject:SSString(term, @"name")];
    return names;
}

static NSArray<NSMutableDictionary *> *EditableRows(NSArray *rows) {
    NSMutableArray *result = [NSMutableArray arrayWithCapacity:rows.count];
    for (NSDictionary *row in rows) [result addObject:[row mutableCopy]];
    return result;
}

@interface SSEditSheet : NSObject
@property (strong) NSWindow *window;
@property NSButton *saveButton;
@property NSTextField *message;
@property NSString *saveTitle;
@property NSString *cancelTitle;
@property (copy) SSCommit commit;
@property (copy, nullable) void (^afterDismiss)(void);
- (void)show:(NSWindow *)parent title:(NSString *)title content:(NSView *)content width:(CGFloat)width;
- (void)save:(id)sender;
- (void)cancel:(id)sender;
- (void)finish;
- (void)finishThen:(void (^)(void))completion;
@end

@implementation SSEditSheet
- (void)show:(NSWindow *)parent title:(NSString *)title content:(NSView *)content width:(CGFloat)width {
    [parent makeKeyAndOrderFront:nil];
    self.window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, width, 200)
                                            styleMask:NSWindowStyleMaskTitled backing:NSBackingStoreBuffered defer:NO];
    self.window.title = title;
    NSView *body = [[NSView alloc] init];
    self.window.contentView = body;
    NSTextField *heading = SSLabelField(title, 21, NSFontWeightSemibold, NSColor.labelColor);
    self.message = [NSTextField wrappingLabelWithString:@""];
    self.message.textColor = NSColor.systemRedColor;
    self.message.font = [NSFont systemFontOfSize:12];
    self.message.hidden = YES;
    NSButton *cancel = SSButton(self.cancelTitle ?: @"取消", nil, self, @selector(cancel:));
    cancel.keyEquivalent = @"\e";
    NSButton *save = SSButton(self.saveTitle ?: @"完成", nil, self, @selector(save:));
    self.saveButton = save;
    save.keyEquivalent = @"\r";
    NSView *buttons = SSStack(@[FlexibleSpacer(), cancel, save], NSUserInterfaceLayoutOrientationHorizontal, 9);
    NSStackView *stack = SSStack(@[heading, content, self.message, buttons], NSUserInterfaceLayoutOrientationVertical, 15);
    stack.translatesAutoresizingMaskIntoConstraints = NO;
    [body addSubview:stack];
    [NSLayoutConstraint activateConstraints:@[
        [stack.topAnchor constraintEqualToAnchor:body.topAnchor constant:22],
        [stack.bottomAnchor constraintEqualToAnchor:body.bottomAnchor constant:-20],
        [stack.leadingAnchor constraintEqualToAnchor:body.leadingAnchor constant:22],
        [stack.trailingAnchor constraintEqualToAnchor:body.trailingAnchor constant:-22],
        [content.widthAnchor constraintEqualToAnchor:stack.widthAnchor],
        [self.message.widthAnchor constraintEqualToAnchor:stack.widthAnchor],
        [buttons.widthAnchor constraintEqualToAnchor:stack.widthAnchor],
        [body.widthAnchor constraintEqualToConstant:width],
    ]];
    // A sheet starts with a small placeholder frame. Size it to the form after
    // installing the constraints so table editors expose their full scroll
    // viewport instead of clipping the lower rows behind the sheet edge.
    [body layoutSubtreeIfNeeded];
    NSSize fitting = [stack fittingSize];
    CGFloat maxHeight = NSScreen.mainScreen.visibleFrame.size.height - 80;
    CGFloat height = MIN(MAX(200, fitting.height + 2), maxHeight);
    [self.window setContentSize:NSMakeSize(width, height)];
    // NSTableView delegates and data sources are weak. Keep the sheet object
    // alive for the duration of the modal sheet so its editable field table
    // continues to provide all rows after the presentation method returns.
    objc_setAssociatedObject(self.window, SSEditSheetAssociationKey, self, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
    [parent beginSheet:self.window completionHandler:^(__unused NSModalResponse result) {
        objc_setAssociatedObject(self.window, SSEditSheetAssociationKey, nil, OBJC_ASSOCIATION_ASSIGN);
        self.window = nil;
        void (^next)(void) = self.afterDismiss;
        self.afterDismiss = nil;
        if (next) [NSRunLoop.mainRunLoop performBlock:next];
    }];
}
- (void)save:(id)sender {}
- (void)cancel:(id)sender { [self finish]; }
- (void)finish { [self.window.sheetParent endSheet:self.window]; }
- (void)finishThen:(void (^)(void))completion {
    self.afterDismiss = completion;
    [self finish];
}
@end

static NSStackView *Form(NSArray<NSView *> *rows) {
    NSStackView *form = SSStack(rows, NSUserInterfaceLayoutOrientationVertical, 8);
    for (NSView *row in rows) [row.widthAnchor constraintEqualToAnchor:form.widthAnchor].active = YES;
    return form;
}

static NSTextView *TextArea(NSFont *font);

@interface SSWorkItemSheet : SSEditSheet
@property SSDocument *document;
@property NSString *requirementID;
@property BOOL update;
@property BOOL create;
@property BOOL busy;
@property NSTextField *project;
@property NSSecureTextField *token;
@property NSTextField *version;
@property NSTextField *identifiers;
@property NSTextField *workItemType;
@property NSTextView *mapping;
@end

@implementation SSWorkItemSheet
- (void)save:(NSButton *)button {
    if (self.busy) return;
    [self.window makeFirstResponder:nil];
    NSString *project = Trim(self.project.stringValue);
    NSString *token = Trim(self.token.stringValue);
    NSString *ids = Trim(self.identifiers.stringValue ?: @"");
    if (!project.length || !token.length || (!self.update && !self.create && !ids.length) ||
        (self.create && !Trim(self.workItemType.stringValue).length)) {
        self.message.stringValue = @"填写项目地址和访问令牌，导入时输入编号，创建时输入工作项类型。";
        self.message.hidden = NO;
        return;
    }
    NSDictionary *before = self.document.model;
    NSDictionary *connection = @{@"endpoint":project, @"token":token, @"version":Trim(self.version.stringValue)};
    NSString *command = self.create ? @"createWorkItem" : (self.update ? @"updateWorkItem" : @"importWorkItems");
    NSDictionary *request = @{@"command":command, @"workItems":connection, @"model":before,
        @"id":self.requirementID, @"value":ids, @"dialect":Trim(self.workItemType.stringValue),
        @"workItemMapping":self.mapping.string};
    self.busy = YES;
    button.enabled = NO;
    self.message.stringValue = @"正在连接 Azure DevOps…";
    self.message.textColor = NSColor.secondaryLabelColor;
    self.message.hidden = NO;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        NSError *error = nil;
        NSDictionary *result = SSRun(request, &error);
        dispatch_async(dispatch_get_main_queue(), ^{
            self.busy = NO;
            button.enabled = YES;
            if (!result || self.document.model != before) {
                self.message.stringValue = error.localizedDescription ?: @"模型在请求期间已更改，请重新加载工作项。";
                self.message.textColor = NSColor.systemRedColor;
                return;
            }
            self.token.stringValue = @"";
            NSString *action = self.create ? @"创建 Azure DevOps 工作项" : (self.update ? @"更新工作项版本" : @"导入工作项");
            [self.document replaceModel:result[@"model"] actionName:action];
            [self finish];
        });
    });
}
- (void)cancel:(id)sender {
    if (!self.busy) [super cancel:sender];
}
@end

void SSConnectWorkItems(NSWindow *parent, SSDocument *document, NSString *requirementID, BOOL update, BOOL create) {
    SSWorkItemSheet *sheet = [[SSWorkItemSheet alloc] init];
    sheet.document = document;
    sheet.requirementID = requirementID;
    sheet.update = update;
    sheet.create = create;
    sheet.saveTitle = update ? @"更新工作项" : (create ? @"创建工作项" : @"导入");
    NSDictionary *requirement = SSRow(SSArray(document.model[@"graph"], @"objects"), requirementID);
    NSDictionary *attrs = requirement[@"attributes"];
    sheet.project = [NSTextField textFieldWithString:SSString(attrs, @"AzureDevOps.Project")];
    sheet.project.placeholderString = @"https://dev.azure.com/组织/项目";
    sheet.project.editable = !update;
    sheet.token = [[NSSecureTextField alloc] initWithFrame:NSZeroRect];
    sheet.version = [NSTextField textFieldWithString:SSString(attrs, @"AzureDevOps.Version")];
    sheet.version.placeholderString = @"7.1";
    sheet.identifiers = [NSTextField textFieldWithString:SSString(attrs, @"AzureDevOps.ID")];
    sheet.identifiers.placeholderString = @"例如 123, 124";
    sheet.identifiers.editable = !update;
    sheet.workItemType = Entry(@"User Story", @"例如 User Story、Task 或 Bug");
    sheet.workItemType.hidden = !create;
    sheet.mapping = TextArea([NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular]);
    sheet.mapping.editable = YES;
    sheet.mapping.string = SSString(attrs, @"AzureDevOps.Mapping");
    if (!sheet.mapping.string.length) sheet.mapping.string = @"Requirement.Title=System.Title\nDescription=System.Description";
    [sheet.mapping setAccessibilityLabel:@"Azure DevOps 字段映射"];
    NSScrollView *mappingScroll = SSScroll(sheet.mapping, YES);
    mappingScroll.borderType = NSBezelBorder;
    [mappingScroll.heightAnchor constraintEqualToConstant:86].active = YES;
    NSMutableArray *rows = [NSMutableArray arrayWithArray:@[FormRow(@"项目地址", sheet.project), FormRow(@"访问令牌", sheet.token),
        FormRow(@"API 版本", sheet.version)]];
    if (create) [rows addObject:FormRow(@"工作项类型", sheet.workItemType)];
    if (!create && !update) [rows addObject:FormRow(@"工作项编号", sheet.identifiers)];
    [rows addObject:FormRow(@"字段映射", mappingScroll)];
    NSString *title = update ? @"更新 Azure DevOps 工作项" : (create ? @"创建 Azure DevOps 工作项" : @"导入 Azure DevOps 工作项");
    [sheet show:parent title:title content:Form(rows) width:590];
}

static NSTableView *EditorTable(id<NSTableViewDelegate,NSTableViewDataSource> owner,
                                NSArray<NSArray *> *definitions, NSString *label) {
    NSTableView *table = [[NSTableView alloc] init];
    table.style = NSTableViewStyleInset;
    table.usesAlternatingRowBackgroundColors = YES;
    table.rowHeight = 30;
    table.delegate = owner;
    table.dataSource = owner;
    table.columnAutoresizingStyle = NSTableViewLastColumnOnlyAutoresizingStyle;
    [table setAccessibilityLabel:label];
    for (NSArray *item in definitions) {
        NSTableColumn *column = [[NSTableColumn alloc] initWithIdentifier:item[0]];
        column.title = item[1];
        column.width = [item[2] doubleValue];
        column.minWidth = MIN(column.width, 48);
        [table addTableColumn:column];
    }
    return table;
}

static NSView *TablePage(NSTableView *table, NSArray<NSView *> *buttons, NSString *hint) {
    NSScrollView *scroll = SSScroll(table, YES);
    [scroll.heightAnchor constraintEqualToConstant:224].active = YES;
    NSTextField *note = [NSTextField wrappingLabelWithString:hint];
    note.textColor = NSColor.secondaryLabelColor;
    note.font = [NSFont systemFontOfSize:11];
    NSStackView *bar = SSStack(buttons, NSUserInterfaceLayoutOrientationHorizontal, 6);
    NSStackView *page = SSStack(@[scroll, bar, note], NSUserInterfaceLayoutOrientationVertical, 8);
    [scroll.widthAnchor constraintEqualToAnchor:page.widthAnchor].active = YES;
    [note.widthAnchor constraintEqualToAnchor:page.widthAnchor].active = YES;
    return page;
}

@interface SSTableSheet : SSEditSheet <NSTableViewDelegate, NSTableViewDataSource, NSTextFieldDelegate>
@property NSDictionary *original;
@property NSDictionary *model;
@property NSPopUpButton *package;
@property NSTableView *keys;
@property NSMutableArray<NSMutableDictionary *> *keyRows;
@property NSTextField *name;
@property NSTextField *code;
@property NSTextField *owner;
@property NSTextField *comment;
@property NSTableView *fields;
@property NSTextField *physicalOptions;
@property NSTableView *indexes;
@property NSMutableArray<NSMutableDictionary *> *columnRows;
@property NSMutableArray<NSMutableDictionary *> *indexRows;
- (void)present:(NSWindow *)parent;
@end

@implementation SSTableSheet
- (void)present:(NSWindow *)parent {
    self.name = Entry(SSString(self.original, @"name"), @"例如 订单");
    self.name.delegate = self;
    if (self.model[@"glossary"]) self.name.toolTip = @"按 Esc 查看术语表中的标准名称。";
    self.code = Entry(SSString(self.original, @"code"), @"例如 orders");
    self.owner = Entry(SSString(self.original, @"owner"), @"可留空");
    self.comment = Entry(SSString(self.original, @"comment"), @"可留空");
    self.physicalOptions = Entry(SSString(self.original, @"physicalOptions"), @"例如 STRICT 或 TABLESPACE …");
    self.package = PackageChoices(self.model, SSString(self.original, @"packageID"), @"");
    self.columnRows = [EditableRows(SSArray(self.original, @"columns")) mutableCopy];
    NSArray *primary = SSArray(self.original, @"primaryKey");
    for (NSMutableDictionary *row in self.columnRows) {
        NSUInteger i = [primary indexOfObject:row[@"id"]];
        row[@"pkOrder"] = i == NSNotFound ? @"" : [NSString stringWithFormat:@"%lu", i+1];
    }
    if (!SSString(self.original, @"id").length) [self addField:nil];
    self.indexRows = [EditableRows(SSArray(self.original, @"indexes")) mutableCopy];
    for (NSMutableDictionary *index in self.indexRows) {
        NSMutableArray *terms = [NSMutableArray array];
        for (NSDictionary *term in SSArray(index, @"terms")) {
            NSDictionary *field = SSRow(self.columnRows, term[@"columnID"]);
            NSString *code = SSString(field, @"code");
            if ([term[@"descending"] boolValue]) code = [code stringByAppendingString:@" DESC"];
            [terms addObject:code];
        }
        index[@"fieldsText"] = [terms componentsJoinedByString:@", "];
        index[@"originalTerms"] = index[@"fieldsText"];
    }

    self.keyRows = [EditableRows(SSArray(self.original, @"keys")) mutableCopy];
    for (NSMutableDictionary *key in self.keyRows) {
        NSMutableArray *codes = [NSMutableArray array];
        for (NSString *id in SSArray(key, @"columnIDs")) {
            [codes addObject:SSString(SSRow(self.columnRows, id), @"code")];
        }
        key[@"fieldsText"] = [codes componentsJoinedByString:@", "];
        key[@"originalTerms"] = key[@"fieldsText"];
    }
    self.fields = EditorTable(nil, @[@[@"code", @"物理名", @117], @[@"name", @"显示名", @103],
        @[@"type", @"类型", @116], @[@"domainID", @"域", @114], @[@"pkOrder", @"主键序", @57], @[@"required", @"必填", @51],
        @[@"identity", @"自增", @51], @[@"sequenceID", @"序列", @114], @[@"default", @"默认值", @115], @[@"comment", @"备注", @120]], @"字段");
    self.indexes = EditorTable(nil, @[@[@"code", @"索引标识", @190], @[@"unique", @"唯一", @63],
        @[@"fieldsText", @"字段顺序", @310], @[@"physicalOptions", @"存储选项", @170]], @"索引");
    [self.fields tableColumnWithIdentifier:@"required"].headerCell.alignment = NSTextAlignmentCenter;
    [self.fields tableColumnWithIdentifier:@"identity"].headerCell.alignment = NSTextAlignmentCenter;
    [self.indexes tableColumnWithIdentifier:@"unique"].headerCell.alignment = NSTextAlignmentCenter;

    self.keys = EditorTable(nil, @[@[@"code", @"候选键标识", @190], @[@"fieldsText", @"字段顺序", @490]], @"候选键");
    // Setting the data source asks for the row count immediately. Assign the
    // table properties first so rowsForTable: can identify each table.
    for (NSTableView *table in @[self.fields, self.keys, self.indexes]) {
        table.delegate = self;
        table.dataSource = self;
    }
    NSSegmentedControl *tabs = [NSSegmentedControl segmentedControlWithLabels:@[@"字段", @"候选键", @"索引"]
        trackingMode:NSSegmentSwitchTrackingSelectOne target:self action:@selector(switchPage:)];
    tabs.selectedSegment = 0;
    [tabs setAccessibilityLabel:@"编辑表的内容"];
    NSView *fields = TablePage(self.fields,
        @[SSButton(@"添加字段", @"plus", self, @selector(addField:)),
          SSButton(@"移除", @"minus", self, @selector(removeField:))],
        @"主键序留空表示普通字段。复合主键使用从 1 开始的顺序编号。");
    NSView *indexes = TablePage(self.indexes,
        @[SSButton(@"添加索引", @"plus", self, @selector(addIndex:)),
          SSButton(@"移除", @"minus", self, @selector(removeIndex:))],
        @"按顺序填写字段物理名，以逗号分隔。降序字段可加 DESC。");
    NSView *keys = TablePage(self.keys,
        @[SSButton(@"添加候选键", @"plus", self, @selector(addKey:)),
          SSButton(@"移除", @"minus", self, @selector(removeKey:))],
        @"按顺序填写字段物理名，以逗号分隔。");
    NSTabView *pages = [[NSTabView alloc] init];
    pages.tabViewType = NSNoTabsNoBorder;
    for (NSView *page in @[fields, keys, indexes]) {
        NSTabViewItem *item = [[NSTabViewItem alloc] initWithIdentifier:@(pages.numberOfTabViewItems)];
        NSView *root = [[NSView alloc] init];
        page.translatesAutoresizingMaskIntoConstraints = NO;
        [root addSubview:page];
        [NSLayoutConstraint activateConstraints:@[[page.topAnchor constraintEqualToAnchor:root.topAnchor],
            [page.leadingAnchor constraintEqualToAnchor:root.leadingAnchor],
            [page.trailingAnchor constraintEqualToAnchor:root.trailingAnchor],
            [page.bottomAnchor constraintLessThanOrEqualToAnchor:root.bottomAnchor]]];
        item.view = root;
        [pages addTabViewItem:item];
    }
    [pages.heightAnchor constraintEqualToConstant:287].active = YES;
    pages.identifier = @"tablePages";
    NSView *content = Form(@[FormRow(@"显示名", self.name), FormRow(@"物理名", self.code),
        FormRow(@"架构 / 所有者", self.owner), FormRow(@"包", self.package), FormRow(@"备注", self.comment),
        FormRow(@"存储选项", self.physicalOptions), tabs, pages]);
    [self show:parent title:SSString(self.original, @"id").length ? @"编辑数据表" : @"新建数据表" content:content width:818];
}

- (void)switchPage:(NSSegmentedControl *)sender {
    [self.window makeFirstResponder:nil];
    for (NSView *view in sender.superview.subviews) {
        if ([view.identifier isEqualToString:@"tablePages"]) [(NSTabView *)view selectTabViewItemAtIndex:sender.selectedSegment];
    }
}

- (void)addField:(id)sender {
    NSMutableDictionary *row = [@{@"id":NSUUID.UUID.UUIDString, @"code":@"", @"name":@"", @"type":@"varchar(255)",
                                   @"default":@"", @"comment":@"", @"pkOrder":@""} mutableCopy];
    if (!self.columnRows.count) {
        [row addEntriesFromDictionary:@{@"code":@"id", @"name":@"ID", @"type":@"bigint", @"pkOrder":@"1", @"required":@YES}];
    }
    [self.columnRows addObject:row];
    [self.fields reloadData];
    [self.fields scrollRowToVisible:self.columnRows.count-1];
}
- (void)addIndex:(id)sender {
    [self.indexRows addObject:[@{@"id":NSUUID.UUID.UUIDString, @"code":@"", @"fieldsText":@"", @"unique":@NO} mutableCopy]];
    [self.indexes reloadData];
    [self.indexes scrollRowToVisible:self.indexRows.count-1];
}
- (void)addKey:(id)sender {
    [self.keyRows addObject:[@{@"id":NSUUID.UUID.UUIDString, @"code":@"", @"fieldsText":@""} mutableCopy]];
    [self.keys reloadData];
    [self.keys scrollRowToVisible:self.keyRows.count-1];
}
- (void)removeKey:(id)sender { [self removeFrom:self.keyRows table:self.keys]; }
- (void)removeField:(id)sender { [self removeFrom:self.columnRows table:self.fields]; }
- (void)removeIndex:(id)sender { [self removeFrom:self.indexRows table:self.indexes]; }
- (void)removeFrom:(NSMutableArray *)rows table:(NSTableView *)table {
    NSInteger row = table.selectedRow;
    if (row < 0) return;
    [self.window makeFirstResponder:nil];
    [rows removeObjectAtIndex:row];
    [table reloadData];
}
- (NSMutableArray *)rowsForTable:(NSTableView *)table {
    if (table == self.fields) return self.columnRows;
    if (table == self.keys) return self.keyRows;
    return self.indexRows;
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table { return [self rowsForTable:table].count; }
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSString *key = column.identifier;
    NSTableCellView *cell = [table makeViewWithIdentifier:key owner:self];
    if (!cell) {
        NSControl *input = [self inputForColumn:column];
        cell = [[NSTableCellView alloc] init];
        cell.identifier = key;
        if ([input isKindOfClass:NSTextField.class]) cell.textField = (NSTextField *)input;
        input.translatesAutoresizingMaskIntoConstraints = NO;
        [cell addSubview:input];
        [input.centerYAnchor constraintEqualToAnchor:cell.centerYAnchor].active = YES;
        if ([input isKindOfClass:NSButton.class] && ![input isKindOfClass:NSPopUpButton.class]) {
            [input.centerXAnchor constraintEqualToAnchor:cell.centerXAnchor].active = YES;
        } else {
            [NSLayoutConstraint activateConstraints:@[
                [input.leadingAnchor constraintEqualToAnchor:cell.leadingAnchor],
                [input.trailingAnchor constraintEqualToAnchor:cell.trailingAnchor],
            ]];
        }
    }
    NSDictionary *value = [self rowsForTable:table][row];
    NSControl *input = (NSControl *)cell.subviews.firstObject;
    if ([input isKindOfClass:NSPopUpButton.class]) {
        NSPopUpButton *popup = (NSPopUpButton *)input;
        NSInteger index = [popup indexOfItemWithRepresentedObject:SSString(value, key)];
        [popup selectItemAtIndex:MAX(0, index)];
    } else if ([input isKindOfClass:NSButton.class]) {
        ((NSButton *)input).state = [value[key] boolValue] ? NSControlStateValueOn : NSControlStateValueOff;
    } else {
        input.stringValue = SSString(value, key);
    }
    return cell;
}
- (NSControl *)inputForColumn:(NSTableColumn *)column {
    NSString *key = column.identifier;
    if ([key isEqual:@"domainID"]) {
        NSMutableArray *items = [NSMutableArray arrayWithObject:@[@"", @"无"]];
        for (NSDictionary *domain in SSArray(self.model, @"domains")) {
            [items addObject:@[domain[@"id"], SSString(domain, @"code")]];
        }
        NSPopUpButton *popup = Choices(items, @"");
        popup.controlSize = NSControlSizeSmall;
        popup.target = self;
        popup.action = @selector(changeDomain:);
        [popup setAccessibilityLabel:@"字段域"];
        return popup;
    }
    if ([key isEqual:@"sequenceID"]) {
        NSMutableArray *items = [NSMutableArray arrayWithObject:@[@"", @"无"]];
        for (NSDictionary *object in SSArray(self.model, @"physicalObjects")) {
            if ([object[@"class"] isEqual:@"Sequence"]) [items addObject:@[object[@"id"], SSGraphName(object)]];
        }
        NSPopUpButton *popup = Choices(items, @"");
        popup.controlSize = NSControlSizeSmall;
        popup.target = self;
        popup.action = @selector(changeSequence:);
        [popup setAccessibilityLabel:@"字段序列"];
        return popup;
    }
    if ([@[@"unique", @"required", @"identity"] containsObject:key]) {
        NSButton *check = [NSButton checkboxWithTitle:@"" target:self action:@selector(changeCheck:)];
        check.identifier = key;
        [check setAccessibilityLabel:column.title];
        return check;
    }
    NSTextField *input = Entry(@"", @"");
    input.bordered = NO;
    input.drawsBackground = NO;
    input.maximumNumberOfLines = 1;
    input.lineBreakMode = NSLineBreakByTruncatingTail;
    input.identifier = key;
    input.delegate = self;
    if ([@[@"code", @"type", @"fieldsText"] containsObject:input.identifier]) {
        input.font = [NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular];
    }
    [input setAccessibilityLabel:column.title];
    return input;
}
- (NSTableView *)tableContaining:(NSView *)view {
    for (NSView *candidate = view.superview; candidate; candidate = candidate.superview) {
        if ([candidate isKindOfClass:NSTableView.class]) return (NSTableView *)candidate;
    }
    return nil;
}
- (void)controlTextDidChange:(NSNotification *)notification {
    NSTextField *field = notification.object;
    NSTableView *table = [self tableContaining:field];
    if (!table) return;
    NSInteger row = [table rowForView:field];
    NSArray *array = [self rowsForTable:table];
    if (row >= 0 && (NSUInteger)row < array.count) array[row][field.identifier] = field.stringValue;
}
- (NSArray<NSString *> *)control:(NSControl *)control textView:(NSTextView *)textView completions:(NSArray<NSString *> *)words
             forPartialWordRange:(NSRange)range indexOfSelectedItem:(NSInteger *)index {
    if (self.model[@"glossary"] && (control == self.name || [control.identifier isEqual:@"name"])) {
        return GlossaryCompletions(self.model[@"glossary"], textView, range);
    }
    return words;
}
- (void)changeDomain:(NSPopUpButton *)popup {
    NSInteger row = [self.fields rowForView:popup];
    if (row < 0 || (NSUInteger)row >= self.columnRows.count) return;
    NSMutableDictionary *field = self.columnRows[row];
    NSString *domainID = Choice(popup);
    if (!domainID.length) {
        NSDictionary *old = SSRow(SSArray(self.model, @"domains"), SSString(field, @"domainID"));
        if (!SSString(field, @"type").length) field[@"type"] = SSString(old, @"type");
        if (!SSString(field, @"default").length) field[@"default"] = SSString(old, @"default");
        if ([old[@"required"] boolValue]) field[@"required"] = @YES;
    } else {
        field[@"type"] = @"";
        field[@"default"] = @"";
        field[@"required"] = @NO;
    }
    field[@"domainID"] = domainID;
    [field removeObjectForKey:@"domainValuesFixed"];
    [self.fields reloadDataForRowIndexes:[NSIndexSet indexSetWithIndex:row]
                         columnIndexes:[NSIndexSet indexSetWithIndexesInRange:NSMakeRange(0, self.fields.numberOfColumns)]];
}
- (void)changeSequence:(NSPopUpButton *)popup {
    NSInteger row = [self.fields rowForView:popup];
    if (row >= 0 && (NSUInteger)row < self.columnRows.count) self.columnRows[row][@"sequenceID"] = Choice(popup);
}
- (void)changeCheck:(NSButton *)button {
    NSTableView *table = [self tableContaining:button];
    NSInteger row = [table rowForView:button];
    NSArray *array = [self rowsForTable:table];
    if (row >= 0 && (NSUInteger)row < array.count) array[row][button.identifier] = @(button.state == NSControlStateValueOn);
}
- (void)save:(id)sender {
    [self.window makeFirstResponder:nil];
    NSString *code = Trim(self.code.stringValue);
    if (!code.length || !self.columnRows.count) {
        [self showMessage:@"请输入表的物理名并至少添加一个字段。"];
        return;
    }
    NSMutableSet *codes = [NSMutableSet set];
    NSMutableDictionary<NSNumber *, NSString *> *keyOrder = [NSMutableDictionary dictionary];
    NSMutableArray *columns = [NSMutableArray array];
    BOOL dameng = [SSString(self.model, @"dialect") isEqual:@"dameng"];
    for (NSMutableDictionary *row in self.columnRows) {
        NSString *fieldCode = Trim(SSString(row, @"code")), *type = Trim(SSString(row, @"type"));
        NSString *codeKey = dameng ? fieldCode : fieldCode.lowercaseString;
        if (!fieldCode.length || (!type.length && !SSString(row, @"domainID").length && !SSRow(SSArray(self.original, @"columns"), row[@"id"])) ||
            [codes containsObject:codeKey]) {
            [self showMessage:@"字段的物理名和类型必须填写，且同一张表的字段名不可重复。"];
            return;
        }
        row[@"code"] = fieldCode;
        row[@"type"] = type;
        [codes addObject:codeKey];
        NSString *order = Trim(SSString(row, @"pkOrder"));
        if (order.length) {
            NSScanner *scanner = [NSScanner scannerWithString:order];
            NSInteger n = 0;
            if (![scanner scanInteger:&n] || !scanner.atEnd || n < 1 || keyOrder[@(n)]) {
                [self showMessage:@"主键序必须是唯一的正整数。"];
                return;
            }
            keyOrder[@(n)] = row[@"id"];
        }
        NSMutableDictionary *saved = [row mutableCopy];
        [saved removeObjectForKey:@"pkOrder"];
        if (![saved[@"identity"] boolValue]) [saved removeObjectForKey:@"identityClause"];
        if (!SSString(saved, @"default").length) [saved removeObjectForKey:@"defaultOnNull"];
        [columns addObject:saved];
    }
    NSMutableArray *primary = [NSMutableArray array];
    for (NSUInteger i = 1; i <= keyOrder.count; i++) {
        if (!keyOrder[@(i)]) {
            [self showMessage:@"复合主键的编号必须从 1 开始连续排列。"];
            return;
        }
        [primary addObject:keyOrder[@(i)]];
    }
    NSMutableArray *indexes = [NSMutableArray array];
    NSMutableSet *indexCodes = [NSMutableSet set];
    for (NSDictionary *row in self.indexRows) {
        NSString *name = Trim(SSString(row, @"code"));
        NSString *codeKey = dameng ? name : name.lowercaseString;
        if (!name.length || [indexCodes containsObject:codeKey]) {
            [self showMessage:@"索引标识必须填写且不能重复。"];
            return;
        }
        [indexCodes addObject:codeKey];
        NSString *text = Trim(SSString(row, @"fieldsText"));
        NSMutableArray *terms = [NSMutableArray array];
        NSMutableSet *used = [NSMutableSet set];
        if (row[@"originalTerms"] && [text isEqualToString:row[@"originalTerms"]]) {
            for (NSDictionary *term in SSArray(row, @"terms")) {
                if (SSRow(columns, term[@"columnID"])) [terms addObject:term];
                else {
                    [self showMessage:[NSString stringWithFormat:@"请用保留的字段更新索引 %@。", name]];
                    return;
                }
            }
        } else {
            for (NSString *raw in [text componentsSeparatedByString:@","]) {
                NSString *code = Trim(raw);
                BOOL desc = [code.uppercaseString hasSuffix:@" DESC"];
                if (desc) code = Trim([code substringToIndex:code.length-5]);
                NSDictionary *field = nil;
                for (NSDictionary *candidate in columns) {
                    NSString *columnCode = SSString(candidate, @"code");
                    if (dameng ? [columnCode isEqual:code] : [columnCode caseInsensitiveCompare:code] == NSOrderedSame) {
                        field = candidate;
                        break;
                    }
                }
                if (!field || [used containsObject:field[@"id"]]) {
                    [self showMessage:[NSString stringWithFormat:@"索引 %@ 包含未知或重复的字段 %@。", name, code]];
                    return;
                }
                [used addObject:field[@"id"]];
                [terms addObject:@{@"columnID":field[@"id"], @"descending":@(desc)}];
            }
        }
        NSMutableDictionary *index = [@{@"id":row[@"id"], @"code":name, @"unique":row[@"unique"] ?: @NO, @"terms":terms} mutableCopy];
        index[@"physicalOptions"] = Trim(SSString(row, @"physicalOptions"));
        if (row[@"sqlModifier"]) index[@"sqlModifier"] = row[@"sqlModifier"];
        if (row[@"keyID"] && [terms isEqual:row[@"terms"]]) index[@"keyID"] = row[@"keyID"];
        [indexes addObject:index];
    }
    NSMutableArray *keys = [NSMutableArray array];
    NSMutableSet *keyCodes = [NSMutableSet set];
    for (NSDictionary *row in self.keyRows) {
        NSString *keyCode = Trim(SSString(row, @"code"));
        NSString *codeKey = dameng ? keyCode : keyCode.lowercaseString;
        NSString *text = Trim(SSString(row, @"fieldsText"));
        NSMutableArray *ids = [NSMutableArray array];
        if (row[@"originalTerms"] && [text isEqual:row[@"originalTerms"]]) {
            for (NSString *id in SSArray(row, @"columnIDs")) if (SSRow(columns, id)) [ids addObject:id];
            if (ids.count != SSArray(row, @"columnIDs").count) {
                [self showMessage:[NSString stringWithFormat:@"请用保留的字段更新候选键 %@。", keyCode]];
                return;
            }
        } else {
            for (NSString *raw in [text componentsSeparatedByString:@","]) {
                NSString *code = Trim(raw);
                NSDictionary *field = nil;
                for (NSDictionary *candidate in columns) {
                    NSString *columnCode = SSString(candidate, @"code");
                    if (dameng ? [columnCode isEqual:code] : [columnCode caseInsensitiveCompare:code] == NSOrderedSame) {
                        field = candidate;
                        break;
                    }
                }
                if (!field || [ids containsObject:field[@"id"]]) {
                    [self showMessage:[NSString stringWithFormat:@"候选键 %@ 包含未知或重复的字段 %@。", keyCode, code]];
                    return;
                }
                [ids addObject:field[@"id"]];
            }
        }
        if (!keyCode.length || !ids.count || [keyCodes containsObject:codeKey]) {
            [self showMessage:@"候选键需要唯一标识和至少一个字段。"];
            return;
        }
        [keyCodes addObject:codeKey];
        [keys addObject:@{@"id":row[@"id"], @"code":keyCode, @"columnIDs":ids}];
    }
    for (NSMutableDictionary *index in indexes) {
        NSString *id = SSString(index, @"keyID");
        if ([id isEqual:@"primary"] ? !primary.count : !SSRow(keys, id)) [index removeObjectForKey:@"keyID"];
    }
    NSMutableDictionary *table = [self.original mutableCopy];
    [table addEntriesFromDictionary:@{@"id":SSString(self.original, @"id").length ? self.original[@"id"] : NSUUID.UUID.UUIDString,
      @"name":Trim(self.name.stringValue), @"code":code, @"owner":Trim(self.owner.stringValue),
      @"comment":self.comment.stringValue, @"packageID":Choice(self.package), @"columns":columns, @"primaryKey":primary,
      @"indexes":indexes, @"keys":keys, @"physicalOptions":Trim(self.physicalOptions.stringValue)}];
    if (!primary.count) [table removeObjectForKey:@"primaryKeyClustering"];
    NSString *error = self.commit(table);
    if (error) [self showMessage:error];
    else [self finish];
}
- (void)showMessage:(NSString *)message {
    self.message.stringValue = message;
    self.message.hidden = NO;
}
@end

void SSEditTable(NSWindow *parent, NSDictionary *model, NSDictionary *table, SSCommit commit) {
    SSTableSheet *sheet = [[SSTableSheet alloc] init];
    sheet.original = table ?: @{};
    sheet.model = model;
    sheet.commit = commit;
    [sheet present:parent];
}

@interface SSReferenceSheet : SSEditSheet <NSTableViewDelegate, NSTableViewDataSource>
@property NSDictionary *original;
@property NSArray<NSDictionary *> *tables;
@property NSString *selectedTable;
@property NSTextField *code;
@property NSPopUpButton *child;
@property NSPopUpButton *parentTable;
@property NSPopUpButton *onDelete;
@property NSPopUpButton *onUpdate;
@property NSTableView *mapping;
@property NSMutableArray<NSMutableDictionary *> *pairs;
- (void)present:(NSWindow *)window;
@end

@implementation SSReferenceSheet
- (void)present:(NSWindow *)window {
    self.pairs = [EditableRows(SSArray(self.original, @"pairs")) mutableCopy];
    NSMutableArray *choices = [NSMutableArray array];
    for (NSDictionary *t in self.tables) [choices addObject:@[t[@"id"], SSLabel(t)]];
    self.code = Entry(SSString(self.original, @"code"), @"留空时生成外键名称");
    self.child = Choices(choices, self.original[@"child"] ?: self.selectedTable);
    self.parentTable = Choices(choices, self.original[@"parent"] ?: @"");
    self.child.target = self.parentTable.target = self;
    self.child.action = self.parentTable.action = @selector(changeTable:);
    if (!self.original[@"id"] && choices.count > 1 && [Choice(self.child) isEqualToString:Choice(self.parentTable)]) {
        [self.parentTable selectItemAtIndex:1];
    }
    NSArray *actions = @[@[@"NO ACTION",@"NO ACTION"], @[@"RESTRICT",@"RESTRICT"], @[@"CASCADE",@"CASCADE"],
                         @[@"SET NULL",@"SET NULL"], @[@"SET DEFAULT",@"SET DEFAULT"]];
    self.onDelete = [self actionPopup:actions old:SSString(self.original, @"onDelete")];
    self.onUpdate = [self actionPopup:actions old:SSString(self.original, @"onUpdate")];
    self.mapping = EditorTable(self, @[@[@"child",@"源字段",@286], @[@"parent",@"目标字段",@286]], @"外键字段映射");
    if (!self.pairs.count) [self addMapping:nil];
    NSView *map = TablePage(self.mapping, @[SSButton(@"添加字段对", @"plus", self, @selector(addMapping:)),
        SSButton(@"移除", @"minus", self, @selector(removeMapping:))],
        @"目标字段须匹配目标表的主键或唯一索引，复合外键按字段顺序添加。");
    NSView *form = Form(@[FormRow(@"外键标识",self.code), FormRow(@"源表",self.child), FormRow(@"目标表",self.parentTable),
                          FormRow(@"删除时",self.onDelete), FormRow(@"更新时",self.onUpdate), map]);
    [self show:window title:self.original[@"id"] ? @"编辑外键" : @"新建外键" content:form width:668];
}
- (NSPopUpButton *)actionPopup:(NSArray *)actions old:(NSString *)old {
    NSPopUpButton *popup = Choices(actions, old);
    if ([old hasPrefix:@"PDM:"]) {
        [popup addItemWithTitle:@"待复核"];
        popup.lastItem.representedObject = old;
        [popup selectItem:popup.lastItem];
    }
    return popup;
}
- (void)changeTable:(id)sender { [self.pairs removeAllObjects]; [self addMapping:nil]; }
- (void)addMapping:(id)sender {
    NSDictionary *child = SSRow(self.tables, Choice(self.child)), *parent = SSRow(self.tables, Choice(self.parentTable));
    NSArray *primary = SSArray(parent, @"primaryKey");
    NSString *parentColumn = self.pairs.count < primary.count ? primary[self.pairs.count] : SSArray(parent, @"columns").firstObject[@"id"];
    NSString *childColumn = @"";
    NSString *targetName = SSString(SSRow(SSArray(parent, @"columns"), parentColumn), @"code");
    NSString *likely = [NSString stringWithFormat:@"%@_%@", SSString(parent, @"code"), targetName];
    for (NSDictionary *column in SSArray(child, @"columns")) {
        if ([SSString(column, @"code") caseInsensitiveCompare:likely] == NSOrderedSame) { childColumn = column[@"id"]; break; }
    }
    [self.pairs addObject:[@{@"child":childColumn, @"parent":parentColumn ?: @""} mutableCopy]];
    [self.mapping reloadData];
}
- (void)removeMapping:(id)sender {
    if (self.mapping.selectedRow < 0) return;
    [self.pairs removeObjectAtIndex:self.mapping.selectedRow];
    [self.mapping reloadData];
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)tableView { return self.pairs.count; }
- (NSView *)tableView:(NSTableView *)tableView viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSString *key = column.identifier;
    NSString *idValue = [key isEqualToString:@"child"] ? Choice(self.child) : Choice(self.parentTable);
    NSDictionary *table = SSRow(self.tables, idValue);
    NSMutableArray *choices = [NSMutableArray arrayWithObject:@[@"",@"选择字段"]];
    for (NSDictionary *field in SSArray(table, @"columns")) [choices addObject:@[field[@"id"], field[@"code"]]];
    NSPopUpButton *picker = Choices(choices, self.pairs[row][key]);
    picker.identifier = key;
    picker.target = self;
    picker.action = @selector(changeMapping:);
    [picker setAccessibilityLabel:column.title];
    return picker;
}
- (void)changeMapping:(NSPopUpButton *)sender {
    NSInteger row = [self.mapping rowForView:sender];
    if (row >= 0 && (NSUInteger)row < self.pairs.count) self.pairs[row][sender.identifier] = Choice(sender);
}
- (void)save:(id)sender {
    NSString *code = Trim(self.code.stringValue);
    if (!code.length) {
        code = [NSString stringWithFormat:@"fk_%@_%@", SSString(SSRow(self.tables, Choice(self.child)), @"code"),
                 SSString(SSRow(self.tables, Choice(self.parentTable)), @"code")];
        NSUInteger suffix = 2;
        NSSet *existing = self.original[@"occupied"] ?: [NSSet set];
        NSString *base = code;
        while ([existing containsObject:code.lowercaseString]) code = [NSString stringWithFormat:@"%@_%lu", base, suffix++];
    }
    NSMutableDictionary *value = [self.original mutableCopy];
    [value removeObjectForKey:@"occupied"];
    [value addEntriesFromDictionary:@{@"id":self.original[@"id"] ?: NSUUID.UUID.UUIDString, @"code":code,
        @"child":Choice(self.child), @"parent":Choice(self.parentTable), @"pairs":self.pairs,
        @"onDelete":Choice(self.onDelete), @"onUpdate":Choice(self.onUpdate),
        @"cardinality":self.original[@"cardinality"] ?: @"0..*"}];
    NSString *error = self.commit(value);
    if (error) { self.message.stringValue = error; self.message.hidden = NO; }
    else [self finish];
}
@end

void SSEditReference(NSWindow *parent, NSDictionary *model, NSDictionary *reference, NSString *selectedTable, SSCommit commit) {
    SSReferenceSheet *sheet = [[SSReferenceSheet alloc] init];
    sheet.tables = SSArray(model, @"tables");
    NSMutableDictionary *original = [reference mutableCopy] ?: [NSMutableDictionary dictionary];
    NSMutableSet *taken = [NSMutableSet set];
    for (NSDictionary *ref in SSArray(model, @"references")) [taken addObject:SSString(ref,@"code").lowercaseString];
    original[@"occupied"] = taken;
    sheet.original = original;
    sheet.selectedTable = selectedTable;
    sheet.commit = commit;
    [sheet present:parent];
}

@interface SSSettingsSheet : SSEditSheet
@property NSTextField *name;
@property NSPopUpButton *dialect;
@property NSPopUpButton *inheritanceNotation;
@end

@implementation SSSettingsSheet
- (void)save:(id)sender {
    NSMutableDictionary *settings = [@{@"name":Trim(self.name.stringValue)} mutableCopy];
    if (self.dialect) settings[@"dialect"] = Choice(self.dialect);
    if (self.inheritanceNotation) settings[@"inheritanceNotation"] = Choice(self.inheritanceNotation);
    NSString *error = self.commit(settings);
    if (error) { self.message.stringValue = error; self.message.hidden = NO; }
    else [self finish];
}
@end

void SSEditModel(NSWindow *parent, NSDictionary *model, SSCommit commit) {
    SSSettingsSheet *sheet = [[SSSettingsSheet alloc] init];
    sheet.name = Entry(SSString(model, @"name"), @"模型名称");
    sheet.commit = commit;
    NSMutableArray *rows = [NSMutableArray arrayWithObject:FormRow(@"名称", sheet.name)];
    NSDictionary *graph = model[@"graph"];
    if ([@[@"cdm", @"ldm"] containsObject:SSString(graph, @"kind")]) {
        sheet.inheritanceNotation = Choices(@[@[@"er", @"E/R · Merise"], @[@"idef1x", @"IDEF1X"], @[@"barker", @"Barker"]],
            SSString(graph, @"inheritanceNotation"));
        [rows addObject:FormRow(@"继承表示法", sheet.inheritanceNotation)];
    } else if (!graph) {
        sheet.dialect = Choices(SSDialects(), SSString(model, @"dialect"));
        [rows addObject:FormRow(@"SQL 方言", sheet.dialect)];
    }
    [sheet show:parent title:@"模型设置" content:Form(rows) width:418];
}

static NSTextView *TextArea(NSFont *font) {
    NSTextView *view = [[NSTextView alloc] initWithFrame:NSMakeRect(0, 0, 620, 380)];
    view.editable = NO;
    view.richText = NO;
    view.font = font;
    view.textContainerInset = NSMakeSize(12, 10);
    view.autoresizingMask = NSViewWidthSizable;
    view.verticallyResizable = YES;
    view.textContainer.widthTracksTextView = YES;
    return view;
}

@interface SSVBScriptSheet : SSEditSheet <NSTextViewDelegate>
@property (weak) SSDocument *document;
@property NSTextView *source;
@property NSTextView *output;
@property NSTextField *filename;
@property NSButton *openSourceButton;
@property NSButton *saveSourceButton;
@property NSUndoManager *sourceUndo;
@property BOOL running;
- (void)showForDocument:(SSDocument *)document window:(NSWindow *)parent;
- (BOOL)loadSourceAtURL:(NSURL *)url error:(NSError **)error;
@end

@implementation SSVBScriptSheet

- (void)showForDocument:(SSDocument *)document window:(NSWindow *)parent {
    self.document = document;
    self.saveTitle = @"运行";
    self.cancelTitle = @"关闭";
    self.source = TextArea([NSFont monospacedSystemFontOfSize:13 weight:NSFontWeightRegular]);
    self.sourceUndo = [[NSUndoManager alloc] init];
    self.source.delegate = self;
    self.source.editable = YES;
    self.source.allowsUndo = YES;
    self.source.automaticQuoteSubstitutionEnabled = NO;
    self.source.automaticDashSubstitutionEnabled = NO;
    self.source.automaticTextReplacementEnabled = NO;
    self.source.automaticSpellingCorrectionEnabled = NO;
    self.source.automaticLinkDetectionEnabled = NO;
    [self.source setAccessibilityLabel:@"VBScript 源码"];
    self.output = TextArea([NSFont systemFontOfSize:12]);
    [self.output setAccessibilityLabel:@"脚本输出"];
    self.filename = SSLabelField(@"未命名.vbs", 12, NSFontWeightMedium, NSColor.secondaryLabelColor);
    [self.filename setContentCompressionResistancePriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
    self.openSourceButton = SSButton(@"打开脚本…", @"folder", self, @selector(openSource:));
    self.saveSourceButton = SSButton(@"另存脚本…", nil, self, @selector(saveSource:));
    NSView *fileControls = SSStack(@[self.openSourceButton, self.saveSourceButton, FlexibleSpacer(), self.filename],
        NSUserInterfaceLayoutOrientationHorizontal, 8);
    NSScrollView *sourceScroll = SSScroll(self.source, NO);
    NSScrollView *outputScroll = SSScroll(self.output, NO);
    sourceScroll.borderType = outputScroll.borderType = NSBezelBorder;
    CGFloat sourceHeight = MAX(155, MIN(280, parent.frame.size.height - 300));
    [sourceScroll.heightAnchor constraintEqualToConstant:sourceHeight].active = YES;
    [outputScroll.heightAnchor constraintEqualToConstant:105].active = YES;
    NSTextField *outputTitle = SSLabelField(@"输出", 12, NSFontWeightSemibold, NSColor.labelColor);
    [self show:parent title:@"编辑/运行脚本" content:Form(@[fileControls, sourceScroll, outputTitle, outputScroll]) width:720];
    self.saveButton.keyEquivalent = [NSString stringWithFormat:@"%C", (unichar)NSF5FunctionKey];
    self.saveButton.keyEquivalentModifierMask = 0;
    [self.window makeFirstResponder:self.source];
}

- (NSUndoManager *)undoManagerForTextView:(NSTextView *)textView { return self.sourceUndo; }

- (BOOL)loadSourceAtURL:(NSURL *)url error:(NSError **)error {
    const NSUInteger maxBytes = 1024 * 1024;
    NSFileHandle *handle = [NSFileHandle fileHandleForReadingFromURL:url error:error];
    if (!handle) return NO;
    NSData *data = [handle readDataUpToLength:maxBytes + 1 error:error];
    [handle closeAndReturnError:nil];
    if (!data) return NO;
    if (data.length > maxBytes) {
        if (error) *error = SSError(@"脚本文件不能超过 1 MB");
        return NO;
    }
    const uint8_t *bytes = data.bytes;
    BOOL unicodeBOM = data.length >= 2 && ((bytes[0] == 0xff && bytes[1] == 0xfe) ||
        (bytes[0] == 0xfe && bytes[1] == 0xff));
    NSString *source = [[NSString alloc] initWithData:data encoding:unicodeBOM ? NSUnicodeStringEncoding : NSUTF8StringEncoding];
    if (!source && !unicodeBOM) {
        NSStringEncoding gb18030 = CFStringConvertEncodingToNSStringEncoding(kCFStringEncodingGB_18030_2000);
        source = [[NSString alloc] initWithData:data encoding:gb18030] ?:
            [[NSString alloc] initWithData:data encoding:NSWindowsCP1252StringEncoding];
    }
    if (!source || [source rangeOfCharacterFromSet:[NSCharacterSet characterSetWithRange:NSMakeRange(0, 1)]].location != NSNotFound) {
        if (error) *error = SSError(@"无法读取脚本编码。支持 UTF-8、带 BOM 的 UTF-16、GB18030 和 Windows-1252。");
        return NO;
    }
    if ([source hasPrefix:@"\uFEFF"]) source = [source substringFromIndex:1];
    source = [[source stringByReplacingOccurrencesOfString:@"\r\n" withString:@"\n"]
        stringByReplacingOccurrencesOfString:@"\r" withString:@"\n"];
    self.source.string = source;
    [self.sourceUndo removeAllActions];
    [self.source setSelectedRange:NSMakeRange(0, 0)];
    [self.source scrollRangeToVisible:NSMakeRange(0, 0)];
    self.filename.stringValue = url.lastPathComponent;
    self.filename.toolTip = url.path;
    self.output.string = @"";
    return YES;
}

- (void)openSource:(id)sender {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:@"vbs"] ?: UTTypePlainText];
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSError *error = nil;
        if (![self loadSourceAtURL:panel.URL error:&error])
            self.output.string = error.localizedDescription ?: @"无法打开脚本";
        [self.window makeFirstResponder:self.source];
    }];
}

- (void)saveSource:(id)sender {
    NSSavePanel *panel = [NSSavePanel savePanel];
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:@"vbs"] ?: UTTypePlainText];
    panel.nameFieldStringValue = self.filename.stringValue;
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSString *source = [self.source.string stringByReplacingOccurrencesOfString:@"\n" withString:@"\r\n"];
        NSData *data = [source dataUsingEncoding:NSUnicodeStringEncoding];
        NSError *error = nil;
        if ([data writeToURL:panel.URL options:NSDataWritingAtomic error:&error]) {
            self.filename.stringValue = panel.URL.lastPathComponent;
            self.filename.toolTip = panel.URL.path;
        } else self.output.string = error.localizedDescription ?: @"无法保存脚本";
    }];
}

- (void)cancel:(id)sender {
    if (!self.running) [super cancel:sender];
}

- (void)save:(id)sender {
    if (self.running) return;
    NSString *source = [self.source.string copy];
    if (![source stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet].length) {
        self.output.string = @"请先输入或打开 VBScript 脚本。";
        return;
    }
    NSDictionary *snapshot = self.document.model;
    if (!snapshot) return;
    self.running = YES;
    self.source.editable = self.openSourceButton.enabled = self.saveSourceButton.enabled = self.saveButton.enabled = NO;
    self.output.string = @"正在运行…";
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        NSError *error = nil;
        NSDictionary *response = SSRun(@{@"command":@"runVBScript", @"model":snapshot, @"value":source}, &error);
        [NSRunLoop.mainRunLoop performBlock:^{
            if (!self.window) return;
            self.running = NO;
            self.source.editable = self.openSourceButton.enabled = self.saveSourceButton.enabled = self.saveButton.enabled = YES;
            if (!response) {
                self.output.string = error.localizedDescription ?: @"脚本未能运行";
                return;
            }
            NSDictionary *report = response[@"script"];
            NSMutableArray *lines = [SSArray(report, @"output") mutableCopy];
            [lines addObjectsFromArray:SSArray(report, @"warnings")];
            NSString *failure = SSString(report, @"failure");
            if (failure.length) {
                [lines addObject:[@"运行失败　" stringByAppendingString:failure]];
            } else if (self.document.model != snapshot) {
                [lines addObject:@"模型在脚本运行期间已修改。请重新运行脚本。"];
            } else {
                NSUInteger changes = [report[@"changedProperties"] unsignedIntegerValue];
                if (changes) {
                    NSUndoManager *undo = self.document.undoManager;
                    // Automatic grouping would wrap this transaction in the current event's undo group.
                    BOOL automaticGroup = undo.groupsByEvent && undo.groupingLevel == 0;
                    if (automaticGroup) undo.groupsByEvent = NO;
                    [undo beginUndoGrouping];
                    [self.document replaceModel:response[@"model"] actionName:@"运行脚本"];
                    [undo endUndoGrouping];
                    if (automaticGroup) undo.groupsByEvent = YES;
                    [lines addObject:[NSString stringWithFormat:@"已更新 %lu 个模型属性。", changes]];
                } else [lines addObject:@"执行完成。模型属性无变化。"];
            }
            self.output.string = [lines componentsJoinedByString:@"\n"];
            [self.output scrollRangeToVisible:NSMakeRange(self.output.string.length, 0)];
        }];
    });
}
@end

void SSRunVBScriptEditor(NSWindow *parent, SSDocument *document) {
    SSVBScriptSheet *sheet = [[SSVBScriptSheet alloc] init];
    [sheet showForDocument:document window:parent];
}

@interface SSXMLPreviewSheet : SSEditSheet
@property NSData *data;
@property (copy) void (^writeDefinition)(NSData *);
@end

@implementation SSXMLPreviewSheet
- (void)save:(id)sender {
    [self finishThen:^{ self.writeDefinition(self.data); }];
}
@end

void SSPreviewXMLDefinition(NSWindow *parent, NSString *text, NSString *extension, void (^save)(NSData *)) {
    SSXMLPreviewSheet *sheet = [[SSXMLPreviewSheet alloc] init];
    sheet.saveTitle = @"保存…";
    sheet.data = [text dataUsingEncoding:NSUTF8StringEncoding];
    sheet.writeDefinition = save;
    NSTextView *editor = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
    editor.string = text;
    editor.editable = NO;
    [editor setAccessibilityLabel:@"生成的 XML 定义"];
    NSScrollView *scroll = SSScroll(editor, YES);
    scroll.borderType = NSBezelBorder;
    [scroll.heightAnchor constraintEqualToConstant:320].active = YES;
    [sheet show:parent title:[NSString stringWithFormat:@"生成 %@ 定义", extension.uppercaseString]
        content:scroll width:760];
}

@interface SSSQLSheet : SSEditSheet <NSTableViewDelegate, NSTableViewDataSource>
@property NSDictionary *model;
@property NSArray<NSDictionary *> *objects;
@property NSTableView *selection;
@property NSPopUpButton *scope;
@property NSButton *dependencies;
@property NSButton *indexes;
@property NSButton *references;
@property NSButton *comments;
@property NSButton *create;
@property NSView *selectionScroll;
@property NSPopUpButton *dialect;
@property NSTextView *sql;
@property NSButton *clipboardButton;
@property NSButton *exportButton;
@property NSButton *advanced;
- (void)refresh:(id)sender;
@end

@implementation SSSQLSheet
- (void)refresh:(id)sender {
    NSError *error = nil;
    BOOL selected = [Choice(self.scope) isEqual:@"selection"];
    self.selectionScroll.hidden = !selected;
    self.dependencies.enabled = selected;
    // Use explicit JSON booleans because boxing a comparison produces an integer.
    NSMutableDictionary *options = [@{
        @"includeDependencies":self.dependencies.state == NSControlStateValueOn ? @YES : @NO,
        @"skipIndexes":self.indexes.state != NSControlStateValueOn ? @YES : @NO,
        @"skipReferences":self.references.state != NSControlStateValueOn ? @YES : @NO,
        @"skipComments":self.comments.state != NSControlStateValueOn ? @YES : @NO,
        @"skipAdvanced":self.advanced.state != NSControlStateValueOn ? @YES : @NO
    } mutableCopy];
    if (selected) {
        NSMutableArray *ids = [NSMutableArray array];
        [self.selection.selectedRowIndexes enumerateIndexesUsingBlock:^(NSUInteger index, BOOL *stop) {
            [ids addObject:self.objects[index][@"id"]];
        }];
        options[@"objectIDs"] = ids;
    }
    NSDictionary *result = SSRun(@{@"command":@"sql", @"model":self.model, @"dialect":Choice(self.dialect), @"options":options}, &error);
    self.sql.string = SSString(result, @"text");
    self.message.hidden = result != nil;
    self.message.stringValue = error.localizedDescription ?: @"";
    self.clipboardButton.enabled = self.exportButton.enabled = result != nil;
    self.create.hidden = ![Choice(self.dialect) isEqual:@"sqlite"];
    self.create.enabled = result != nil;
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table { return self.objects.count; }
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSDictionary *object = self.objects[row];
    NSString *class = SSString(object, @"class");
    NSString *label = class.length ? [NSString stringWithFormat:@"%@ · %@", SSAdvancedClassLabel(class), SSGraphName(object)] : SSLabel(object);
    return SSLabelField(label, 12, NSFontWeightMedium, NSColor.labelColor);
}
- (void)tableViewSelectionDidChange:(NSNotification *)note { [self refresh:nil]; }
- (void)createDatabase:(id)sender {
    NSSavePanel *panel = [NSSavePanel savePanel];
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:@"sqlite"] ?: UTTypeData];
    panel.nameFieldStringValue = [SSString(self.model, @"name") stringByAppendingPathExtension:@"sqlite"];
    if ([panel runModal] != NSModalResponseOK) return;
    NSError *error = nil;
    if (!SSRun(@{@"command":@"applySQLite", @"path":panel.URL.path, @"value":self.sql.string, @"create":@YES}, &error)) {
        self.message.stringValue = error.localizedDescription;
        self.message.hidden = NO;
    } else {
        [self finish];
        [NSWorkspace.sharedWorkspace activateFileViewerSelectingURLs:@[panel.URL]];
    }
}
- (void)copySQL:(id)sender {
    [NSPasteboard.generalPasteboard clearContents];
    [NSPasteboard.generalPasteboard setString:self.sql.string forType:NSPasteboardTypeString];
}
- (void)exportSQL:(id)sender {
    NSSavePanel *panel = [NSSavePanel savePanel];
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:@"sql"] ?: UTTypePlainText];
    panel.nameFieldStringValue = [SSString(self.model, @"name") stringByAppendingPathExtension:@"sql"];
    if ([panel runModal] != NSModalResponseOK) return;
    NSError *error = nil;
    if (![self.sql.string writeToURL:panel.URL atomically:YES encoding:NSUTF8StringEncoding error:&error]) {
        SSShowError(self.window, error);
        return;
    }
    [self finish];
}
- (void)save:(id)sender { [self finish]; }
@end

void SSPreviewSQL(NSWindow *parent, NSDictionary *model) {
    SSSQLSheet *sheet = [[SSSQLSheet alloc] init];
    sheet.model = model;
    sheet.dialect = Choices(SSDialects(), SSString(model, @"dialect"));
    sheet.dialect.target = sheet;
    sheet.dialect.action = @selector(refresh:);
    sheet.scope = Choices(@[@[@"all", @"整个模型"], @[@"selection", @"所选对象"]], @"all");
    sheet.scope.target = sheet;
    sheet.scope.action = @selector(refresh:);
    NSArray *advanced = SSArray(SSRun(@{@"command":@"sqlObjects", @"model":model}, nil), @"objects");
    sheet.objects = [[SSArray(model, @"tables") arrayByAddingObjectsFromArray:SSArray(model, @"views")] arrayByAddingObjectsFromArray:advanced];
    sheet.selection = EditorTable(sheet, @[@[@"object", @"数据库对象", @657]], @"要生成的对象");
    sheet.selection.allowsMultipleSelection = YES;
    sheet.selectionScroll = SSScroll(sheet.selection, NO);
    [sheet.selectionScroll.heightAnchor constraintEqualToConstant:112].active = YES;
    sheet.dependencies = [NSButton checkboxWithTitle:@"包含依赖" target:sheet action:@selector(refresh:)];
    sheet.indexes = [NSButton checkboxWithTitle:@"索引" target:sheet action:@selector(refresh:)];
    sheet.references = [NSButton checkboxWithTitle:@"外键" target:sheet action:@selector(refresh:)];
    sheet.comments = [NSButton checkboxWithTitle:@"注释" target:sheet action:@selector(refresh:)];
    sheet.advanced = [NSButton checkboxWithTitle:@"高级对象" target:sheet action:@selector(refresh:)];
    for (NSButton *button in @[sheet.dependencies, sheet.indexes, sheet.references, sheet.comments, sheet.advanced]) button.state = NSControlStateValueOn;
    sheet.sql = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
    [sheet.sql setAccessibilityLabel:@"生成的 SQL"];
    NSScrollView *scroll = SSScroll(sheet.sql, NO);
    scroll.borderType = NSBezelBorder;
    [scroll.heightAnchor constraintEqualToConstant:282].active = YES;
    sheet.clipboardButton = SSButton(@"复制 SQL", @"doc.on.doc", sheet, @selector(copySQL:));
    sheet.exportButton = SSButton(@"保存 SQL…", @"square.and.arrow.down", sheet, @selector(exportSQL:));
    sheet.create = SSButton(@"创建 SQLite 数据库…", @"cylinder", sheet, @selector(createDatabase:));
    NSView *options = SSStack(@[sheet.dependencies, sheet.indexes, sheet.references, sheet.comments, sheet.advanced], NSUserInterfaceLayoutOrientationHorizontal, 12);
    NSStackView *content = Form(@[FormRow(@"目标数据库", sheet.dialect), FormRow(@"生成范围", sheet.scope), sheet.selectionScroll,
        FormRow(@"选项", options), scroll,
        SSStack(@[sheet.create, FlexibleSpacer(), sheet.clipboardButton, sheet.exportButton], NSUserInterfaceLayoutOrientationHorizontal, 8)]);
    [sheet show:parent title:@"生成 SQL" content:content width:770];
    [sheet refresh:nil];
}

@interface SSIssueSheet : SSEditSheet <NSTableViewDataSource, NSTableViewDelegate>
@property NSArray *issues;
@property NSTableView *table;
@property NSButton *locate;
@property (copy) void (^locateIssue)(NSString *identifier);
- (void)jumpToIssue:(id)sender;
@end
@implementation SSIssueSheet
- (NSInteger)numberOfRowsInTableView:(NSTableView *)tableView { return self.issues.count; }
- (NSView *)tableView:(NSTableView *)tableView viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSDictionary *issue = self.issues[row];
    NSString *value = [column.identifier isEqual:@"severity"] ?
        ([SSString(issue, @"severity") isEqual:@"error"] ? @"错误" : @"警告") : SSString(issue, @"message");
    NSColor *color = [column.identifier isEqual:@"severity"] && [SSString(issue, @"severity") isEqual:@"error"] ?
        NSColor.systemRedColor : NSColor.labelColor;
    return SSLabelField(value, 12, NSFontWeightRegular, color);
}
- (void)tableViewSelectionDidChange:(NSNotification *)notification {
    NSInteger selectedRow = self.table.selectedRow;
    if (selectedRow < 0 || (NSUInteger)selectedRow >= self.issues.count) {
        self.locate.enabled = NO;
        return;
    }
    NSString *identifier = SSString(self.issues[(NSUInteger)selectedRow], @"objectID");
    self.locate.enabled = identifier.length > 0;
}
- (void)jumpToIssue:(id)sender {
    NSInteger row = self.table.selectedRow;
    if (row < 0 || (NSUInteger)row >= self.issues.count) return;
    NSString *identifier = SSString(self.issues[(NSUInteger)row], @"objectID");
    if (!identifier.length) return;
    [self finishThen:^{ self.locateIssue(identifier); }];
}
- (void)save:(id)sender {
    if (self.issues.count == 0) [self finish];
    else [self jumpToIssue:sender];
}
@end

void SSShowIssues(NSWindow *parent, NSArray *issues, void (^locate)(NSString *identifier)) {
    SSIssueSheet *sheet = [[SSIssueSheet alloc] init];
    sheet.issues = issues;
    sheet.locateIssue = locate;
    NSView *content;
    if (issues.count) {
        sheet.saveTitle = @"定位";
        sheet.table = EditorTable(sheet, @[@[@"severity", @"级别", @72], @[@"message", @"问题", @480]], @"模型检查");
        sheet.table.doubleAction = @selector(jumpToIssue:);
        sheet.table.target = sheet;
        NSScrollView *scroll = SSScroll(sheet.table, YES);
        [scroll.heightAnchor constraintEqualToConstant:238].active = YES;
        content = Form(@[scroll]);
    } else {
        sheet.saveTitle = @"完成";
        content = SSLabelField(@"模型检查通过。", 13, NSFontWeightRegular, NSColor.secondaryLabelColor);
        [content.heightAnchor constraintGreaterThanOrEqualToConstant:34].active = YES;
    }
    [sheet show:parent title:@"模型检查" content:content width:590];
    sheet.locate = sheet.saveButton;
    if (issues.count) {
        sheet.locate.enabled = NO;
    }
}

@interface SSPhysicalSheet : SSEditSheet
@property NSDictionary *original;
@property NSDictionary *model;
@property NSString *kind;
@property NSMutableDictionary<NSString *, NSView *> *inputs;
- (void)present:(NSWindow *)parent;
@end

@implementation SSPhysicalSheet
- (NSView *)entry:(NSString *)key label:(NSString *)label {
    NSTextField *field = Entry(SSString(self.original, key), @"");
    self.inputs[key] = field;
    return FormRow(label, field);
}

- (NSButton *)checkbox:(NSString *)title key:(NSString *)key checked:(BOOL)checked {
    NSButton *button = [NSButton checkboxWithTitle:title target:nil action:nil];
    button.state = checked ? NSControlStateValueOn : NSControlStateValueOff;
    self.inputs[key] = button;
    return button;
}

- (void)present:(NSWindow *)parent {
    self.inputs = [NSMutableDictionary dictionary];
    NSString *kind = self.kind;
    NSString *label = @{@"domain":@"域", @"view":@"视图", @"diagram":@"物理图", @"package":@"包"}[kind];
    NSMutableArray *rows = [NSMutableArray arrayWithArray:@[[self entry:@"name" label:@"显示名"], [self entry:@"code" label:@"标识"]]];
    NSString *packageKey = [kind isEqual:@"package"] ? @"parentID" : @"packageID";
    NSPopUpButton *package = PackageChoices(self.model, SSString(self.original, packageKey), [kind isEqual:@"package"] ? SSString(self.original, @"id") : @"");
    self.inputs[packageKey] = package;
    [rows addObject:FormRow(@"所属包", package)];
    if (![kind isEqual:@"diagram"]) [rows addObject:[self entry:@"comment" label:@"备注"]];
    if ([kind isEqual:@"domain"]) {
        [rows addObjectsFromArray:@[[self entry:@"type" label:@"数据类型"], [self entry:@"default" label:@"默认值"],
            [self entry:@"check" label:@"检查表达式"], [self checkbox:@"字段必填" key:@"required" checked:[self.original[@"required"] boolValue]]]];
        if (SSString(self.original, @"id").length) {
            [rows addObject:[self checkbox:@"将域的变更应用到引用字段" key:@"cascade" checked:YES]];
        }
    }
    if ([kind isEqual:@"view"]) {
        [rows addObject:[self entry:@"owner" label:@"架构 / 所有者"]];
        [rows addObject:[self checkbox:@"物化视图" key:@"materialized" checked:[self.original[@"materialized"] boolValue]]];
        NSTextView *query = [[NSTextView alloc] initWithFrame:NSMakeRect(0, 0, 400, 188)];
        query.richText = NO;
        query.allowsUndo = YES;
        query.automaticQuoteSubstitutionEnabled = NO;
        query.automaticDashSubstitutionEnabled = NO;
        query.font = [NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular];
        query.string = SSString(self.original, @"query");
        query.textContainerInset = NSMakeSize(9, 8);
        [query setAccessibilityLabel:@"视图查询"];
        self.inputs[@"query"] = query;
        NSScrollView *scroll = SSScroll(query, YES);
        scroll.borderType = NSBezelBorder;
        [scroll.heightAnchor constraintEqualToConstant:187].active = YES;
        [rows addObject:FormRow(@"SQL 查询", scroll)];
    }
    NSString *title = [NSString stringWithFormat:@"%@%@", SSString(self.original, @"id").length ? @"编辑" : @"新建", label];
    [self show:parent title:title content:Form(rows) width:[kind isEqual:@"view"] ? 704 : 532];
}

- (void)save:(id)sender {
    [self.window makeFirstResponder:nil];
    NSMutableDictionary *values = [self.original mutableCopy];
    if (!SSString(values, @"id").length) values[@"id"] = NSUUID.UUID.UUIDString;
    for (NSString *key in self.inputs) {
        NSView *input = self.inputs[key];
        if ([input isKindOfClass:NSTextField.class]) values[key] = Trim(((NSTextField *)input).stringValue);
        else if ([input isKindOfClass:NSPopUpButton.class]) values[key] = Choice((NSPopUpButton *)input);
        else if ([input isKindOfClass:NSButton.class]) values[key] = @(((NSButton *)input).state == NSControlStateValueOn);
        else if ([input isKindOfClass:NSTextView.class]) values[key] = Trim(((NSTextView *)input).string);
    }
    if (!SSString(values, @"name").length) values[@"name"] = SSString(values, @"code");
    if (!SSString(values, @"code").length) values[@"code"] = SSString(values, @"name");
    NSString *error = self.commit(values);
    if (!error) [self finish];
    else {
        self.message.stringValue = error;
        self.message.hidden = NO;
    }
}
@end

void SSEditPhysicalObject(NSWindow *parent, NSString *kind, NSDictionary *model, NSDictionary *object, SSCommit commit) {
    SSPhysicalSheet *sheet = [[SSPhysicalSheet alloc] init];
    sheet.kind = kind;
    sheet.original = object ?: @{};
    sheet.model = model;
    sheet.commit = commit;
    [sheet present:parent];
}

static BOOL SaveResult(NSWindow *window, NSString *name, NSString *extension, NSString *text) {
    NSSavePanel *panel = [NSSavePanel savePanel];
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:extension] ?: UTTypePlainText];
    panel.nameFieldStringValue = [name stringByAppendingPathExtension:extension];
    if ([panel runModal] != NSModalResponseOK) return NO;
    NSError *error = nil;
    if (![text writeToURL:panel.URL atomically:YES encoding:NSUTF8StringEncoding error:&error]) {
        SSShowError(window, error);
        return NO;
    }
    return YES;
}

@interface SSCompareSheet : SSEditSheet <NSTableViewDelegate, NSTableViewDataSource>
@property NSArray<NSDictionary *> *changes;
@property NSArray<NSDictionary *> *visibleChanges;
@property NSTableView *list;
@property NSTextView *detail;
@property NSSearchField *filter;
@property NSPopUpButton *operationFilter;
@property NSPopUpButton *kindFilter;
@property NSPopUpButton *collectionFilter;
@property NSPopUpButton *propertyFilter;
@property BOOL canMerge;
@end

@implementation SSCompareSheet
- (NSString *)actionLabel:(NSDictionary *)change {
    return @{@"add":@"新增", @"update":@"修改", @"delete":@"移除"}[change[@"operation"]] ?: @"";
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table { return self.visibleChanges.count; }
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSDictionary *item = self.visibleChanges[row];
    NSString *label = [column.identifier isEqual:@"operation"] ? [self actionLabel:item] : SSString(item, column.identifier);
    return SSLabelField(label, 12, NSFontWeightMedium, NSColor.labelColor);
}
- (NSString *)descriptionOfChange:(NSDictionary *)change {
    NSMutableArray *lines = [NSMutableArray arrayWithObject:[NSString stringWithFormat:@"%@  %@", [self actionLabel:change], change[@"code"]]];
    for (NSDictionary *property in SSArray(change, @"properties")) {
        [lines addObject:[NSString stringWithFormat:@"%@\n  %@\n  → %@", property[@"property"], property[@"before"], property[@"after"]]];
    }
    return [lines componentsJoinedByString:@"\n"];
}
- (void)tableViewSelectionDidChange:(NSNotification *)note { [self updateDetail]; }
- (void)updateDetail {
    NSInteger row = self.list.selectedRow;
    self.detail.string = row >= 0 && (NSUInteger)row < self.visibleChanges.count ?
        [self descriptionOfChange:self.visibleChanges[row]] : @"";
}
- (void)applyFilters {
    NSString *query = self.filter.stringValue;
    NSString *operation = Choice(self.operationFilter);
    NSString *kind = Choice(self.kindFilter);
    NSString *collection = Choice(self.collectionFilter);
    NSString *property = Choice(self.propertyFilter);
    NSMutableArray *filtered = [NSMutableArray array];
    for (NSDictionary *change in self.changes) {
        if (operation.length && ![SSString(change, @"operation") isEqual:operation]) continue;
        if (kind.length && ![SSString(change, @"kind") isEqual:kind]) continue;
        if (collection.length && ![SSString(change, @"collection") isEqual:collection]) continue;
        NSMutableDictionary *scoped = [change mutableCopy];
        NSArray *properties = SSArray(change, @"properties");
        if (property.length) {
            NSMutableArray *selected = [NSMutableArray array];
            for (NSDictionary *item in properties) {
                if ([SSString(item, @"property") isEqual:property]) [selected addObject:item];
            }
            if (!selected.count) continue;
            scoped[@"properties"] = selected;
        }
        if (query.length) {
            BOOL matches = [SSString(change, @"code") localizedCaseInsensitiveContainsString:query]
                || [SSString(change, @"kind") localizedCaseInsensitiveContainsString:query]
                || [SSString(change, @"collection") localizedCaseInsensitiveContainsString:query]
                || [[self actionLabel:change] localizedCaseInsensitiveContainsString:query];
            if (!matches) {
                for (NSDictionary *item in properties) {
                    if ([SSString(item, @"property") localizedCaseInsensitiveContainsString:query]
                        || [SSString(item, @"before") localizedCaseInsensitiveContainsString:query]
                        || [SSString(item, @"after") localizedCaseInsensitiveContainsString:query]) {
                        matches = YES;
                        break;
                    }
                }
            }
            if (!matches) continue;
        }
        [filtered addObject:scoped];
    }
    self.visibleChanges = filtered;
    [self.list deselectAll:nil];
    [self.list reloadData];
    [self updateDetail];
}
- (void)filterChanges:(id)sender { [self applyFilters]; }
- (void)saveComparison:(id)sender {
	SaveResult(self.window, @"模型比较", @"txt", [self comparisonText]);
}
- (NSString *)comparisonText {
    NSMutableArray *lines = [NSMutableArray array];
    for (NSDictionary *change in self.visibleChanges) [lines addObject:[self descriptionOfChange:change]];
    return [lines componentsJoinedByString:@"\n\n"];
}
- (void)printComparison:(id)sender {
	NSTextView *report = [[NSTextView alloc] initWithFrame:NSMakeRect(0, 0, 680, 900)];
	report.string = self.comparisonText;
	report.font = [NSFont monospacedSystemFontOfSize:10 weight:NSFontWeightRegular];
	report.textContainer.containerSize = NSMakeSize(680, CGFLOAT_MAX);
	report.textContainer.widthTracksTextView = YES;
	report.verticallyResizable = YES;
	report.horizontallyResizable = NO;
	report.maxSize = NSMakeSize(680, CGFLOAT_MAX);
	NSPrintInfo *settings = NSPrintInfo.sharedPrintInfo.copy;
	settings.horizontalPagination = NSPrintingPaginationModeFit;
	NSPrintOperation *operation = [NSPrintOperation printOperationWithView:report printInfo:settings];
	operation.showsPrintPanel = YES;
	[operation runOperationModalForWindow:self.window delegate:nil didRunSelector:nil contextInfo:NULL];
}
- (void)save:(id)sender {
    if (!self.canMerge || !self.list.selectedRowIndexes.count) {
        [self finish];
        return;
    }
    NSMutableArray *ids = [NSMutableArray array];
    [self.list.selectedRowIndexes enumerateIndexesUsingBlock:^(NSUInteger index, BOOL *stop) {
        [ids addObject:self.visibleChanges[index][@"id"]];
    }];
    NSString *error = self.commit(@{@"changeIDs":ids});
    if (error) {
        self.message.stringValue = error;
        self.message.hidden = NO;
    } else [self finish];
}
@end

void SSShowComparison(NSWindow *parent, NSArray *changes, SSCommit commit) {
    SSShowComparisonWithNotice(parent, changes, @"", commit);
}

void SSShowComparisonWithNotice(NSWindow *parent, NSArray *changes, NSString *notice, SSCommit commit) {
    SSCompareSheet *sheet = [[SSCompareSheet alloc] init];
    sheet.changes = sheet.visibleChanges = changes;
    sheet.commit = commit;
    sheet.canMerge = ![changes indexesOfObjectsPassingTest:^BOOL(NSDictionary *change, NSUInteger index, BOOL *stop) {
        return [@[@"graph:target", @"model:target"] containsObject:change[@"id"]];
    }].count;
    sheet.saveTitle = changes.count ? (sheet.canMerge ? @"合并所选变更" : @"关闭") : @"完成";
    sheet.filter = [[NSSearchField alloc] init];
    sheet.filter.placeholderString = @"筛选差异";
    sheet.filter.target = sheet;
    sheet.filter.action = @selector(filterChanges:);
    sheet.operationFilter = Choices(@[@[@"", @"全部差异"], @[@"add", @"新增"],
        @[@"update", @"修改"], @[@"delete", @"移除"]], @"");
    [sheet.operationFilter setAccessibilityLabel:@"差异类型"];
    sheet.operationFilter.target = sheet;
    sheet.operationFilter.action = @selector(filterChanges:);
    NSMutableSet *kinds = [NSMutableSet set], *collections = [NSMutableSet set], *properties = [NSMutableSet set];
    for (NSDictionary *change in changes) {
        if (SSString(change, @"kind").length) [kinds addObject:SSString(change, @"kind")];
        if (SSString(change, @"collection").length) [collections addObject:SSString(change, @"collection")];
        for (NSDictionary *property in SSArray(change, @"properties")) {
            if (SSString(property, @"property").length) [properties addObject:SSString(property, @"property")];
        }
    }
    NSArray *sortedKinds = [[kinds allObjects] sortedArrayUsingSelector:@selector(localizedStandardCompare:)];
    NSArray *sortedCollections = [[collections allObjects] sortedArrayUsingSelector:@selector(localizedStandardCompare:)];
    NSArray *sortedProperties = [[properties allObjects] sortedArrayUsingSelector:@selector(localizedStandardCompare:)];
    NSMutableArray *kindChoices = [NSMutableArray arrayWithObject:@[@"", @"全部对象类型"]];
    NSMutableArray *collectionChoices = [NSMutableArray arrayWithObject:@[@"", @"全部集合"]];
    NSMutableArray *propertyChoices = [NSMutableArray arrayWithObject:@[@"", @"全部属性"]];
    for (NSString *value in sortedKinds) [kindChoices addObject:@[value, value]];
    for (NSString *value in sortedCollections) [collectionChoices addObject:@[value, value]];
    for (NSString *value in sortedProperties) [propertyChoices addObject:@[value, value]];
    sheet.kindFilter = Choices(kindChoices, @"");
    sheet.collectionFilter = Choices(collectionChoices, @"");
    sheet.propertyFilter = Choices(propertyChoices, @"");
    [sheet.kindFilter setAccessibilityLabel:@"比较对象类型"];
    [sheet.collectionFilter setAccessibilityLabel:@"比较集合"];
    [sheet.propertyFilter setAccessibilityLabel:@"比较属性"];
    for (NSPopUpButton *filter in @[sheet.kindFilter, sheet.collectionFilter, sheet.propertyFilter]) {
        filter.target = sheet;
        filter.action = @selector(filterChanges:);
    }
    sheet.list = EditorTable(sheet, @[@[@"operation", @"变更", @90], @[@"kind", @"对象类型", @126],
        @[@"code", @"对象", @500]], @"模型差异");
    sheet.list.allowsMultipleSelection = YES;
    NSScrollView *list = SSScroll(sheet.list, NO);
    [list.heightAnchor constraintEqualToConstant:198].active = YES;
    sheet.detail = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
    [sheet.detail setAccessibilityLabel:@"模型差异详情"];
    NSScrollView *detail = SSScroll(sheet.detail, NO);
    [detail.heightAnchor constraintEqualToConstant:184].active = YES;
    NSView *filterBar = SSStack(@[sheet.filter, sheet.operationFilter], NSUserInterfaceLayoutOrientationHorizontal, 8);
    [sheet.operationFilter.widthAnchor constraintEqualToConstant:142].active = YES;
    NSView *scopeBar = SSStack(@[sheet.kindFilter, sheet.collectionFilter, sheet.propertyFilter], NSUserInterfaceLayoutOrientationHorizontal, 8);
    [sheet.kindFilter.widthAnchor constraintEqualToConstant:142].active = YES;
    [sheet.collectionFilter.widthAnchor constraintEqualToConstant:142].active = YES;
    [sheet.propertyFilter.widthAnchor constraintEqualToConstant:142].active = YES;
    NSString *statusText = !sheet.canMerge ? @"模型目标不同，仅可查看和导出差异。" :
        (changes.count ? @"选择要合并的变更，可按住 ⌘ 多选。" : @"没有发现对象差异。");
    NSTextField *status = SSLabelField(statusText,
        12, NSFontWeightRegular, NSColor.secondaryLabelColor);
    NSView *bar = SSStack(@[status, FlexibleSpacer(), SSButton(@"打印…", @"printer", sheet, @selector(printComparison:)),
        SSButton(@"保存比较结果…", @"square.and.arrow.down", sheet, @selector(saveComparison:))],
        NSUserInterfaceLayoutOrientationHorizontal, 7);
    NSMutableArray *rows = [NSMutableArray arrayWithArray:@[filterBar, scopeBar, list, detail, bar]];
    if (notice.length) {
        NSTextField *label = [NSTextField wrappingLabelWithString:notice];
        label.textColor = NSColor.secondaryLabelColor;
        label.font = [NSFont systemFontOfSize:12];
        [rows insertObject:label atIndex:0];
    }
    [sheet show:parent title:@"比较与合并模型" content:Form(rows) width:760];
}

@interface SSMigrationSheet : SSEditSheet
@property NSDictionary *plan;
@property NSString *path;
@end

@implementation SSMigrationSheet
- (void)exportScript:(id)sender {
    NSString *sql = SSString(self.plan, @"script");
    NSString *wrapped = [NSString stringWithFormat:@"PRAGMA foreign_keys=OFF;\nPRAGMA legacy_alter_table=ON;\nBEGIN IMMEDIATE;\n%@\nPRAGMA foreign_key_check;\nCOMMIT;\nPRAGMA foreign_keys=ON;\n", sql];
    SaveResult(self.window, @"SQLite 变更", @"sql", wrapped);
}
- (void)applyMigration:(id)sender {
    NSAlert *alert = [[NSAlert alloc] init];
    alert.messageText = @"将变更应用到 SQLite 数据库？";
    alert.informativeText = [[@[self.path] arrayByAddingObjectsFromArray:SSArray(self.plan, @"warnings")] componentsJoinedByString:@"\n"];
    [alert addButtonWithTitle:@"应用"].hasDestructiveAction = YES;
    [alert addButtonWithTitle:@"取消"];
    [alert beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response != NSAlertFirstButtonReturn) return;
        NSError *error = nil;
        if (SSRun(@{@"command":@"applyMigration", @"path":self.path, @"migration":self.plan}, &error)) {
            [self finish];
        } else {
            self.message.stringValue = error.localizedDescription;
            self.message.hidden = NO;
        }
    }];
}
- (void)save:(id)sender { [self finish]; }
@end

void SSShowMigration(NSWindow *parent, NSDictionary *plan, NSString *path) {
    SSMigrationSheet *sheet = [[SSMigrationSheet alloc] init];
    sheet.plan = plan;
    sheet.path = path;
    NSTextView *script = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
    NSString *sql = SSString(plan, @"script");
    script.string = sql.length ? sql : @"数据库定义没有变化。";
    NSScrollView *scroll = SSScroll(script, NO);
    [scroll.heightAnchor constraintEqualToConstant:328].active = YES;
    NSButton *save = SSButton(@"保存 SQL…", @"square.and.arrow.down", sheet, @selector(exportScript:));
    save.enabled = sql.length > 0;
    NSButton *apply = SSButton(@"应用到数据库…", @"cylinder", sheet, @selector(applyMigration:));
    apply.hidden = !SSString(plan, @"signature").length;
    NSTextField *warnings = [NSTextField wrappingLabelWithString:[SSArray(plan, @"warnings") componentsJoinedByString:@"\n"]];
    warnings.maximumNumberOfLines = 4;
    warnings.textColor = NSColor.secondaryLabelColor;
    warnings.hidden = !warnings.stringValue.length;
    [sheet show:parent title:@"SQLite 变更脚本" content:Form(@[warnings, scroll,
        SSStack(@[FlexibleSpacer(), save, apply], NSUserInterfaceLayoutOrientationHorizontal, 8)]) width:742];
}

@interface SSQuerySheet : SSEditSheet <NSTableViewDelegate, NSTableViewDataSource>
@property NSString *path;
@property NSTextView *query;
@property NSTableView *results;
@property NSArray *rows;
@property NSTextField *status;
- (void)display:(NSDictionary *)output;
@end

@implementation SSQuerySheet
- (void)executeQuery:(NSButton *)sender {
    NSString *sql = self.query.string;
    NSString *path = self.path;
    sender.enabled = NO;
    self.status.stringValue = @"正在查询…";
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        NSError *error = nil;
        NSDictionary *output = SSRun(@{@"command":@"querySQLite", @"path":path, @"value":sql}, &error)[@"query"];
        dispatch_async(dispatch_get_main_queue(), ^{
            sender.enabled = YES;
            if (!output) {
                self.status.stringValue = error.localizedDescription;
                return;
            }
            [self display:output];
            self.status.stringValue = [NSString stringWithFormat:@"%lu 行%@", self.rows.count, [output[@"truncated"] boolValue] ? @"（显示前 1000 行）" : @""];
        });
    });
}
- (void)display:(NSDictionary *)output {
    for (NSTableColumn *column in self.results.tableColumns.copy) [self.results removeTableColumn:column];
    self.rows = SSArray(output, @"rows");
    NSArray *headers = SSArray(output, @"headers");
    for (NSUInteger i = 0; i < headers.count; i++) {
        NSTableColumn *column = [[NSTableColumn alloc] initWithIdentifier:[@(i) stringValue]];
        column.title = headers[i];
        column.minWidth = 74;
        column.width = i == 0 ? 205 : 115;
        [self.results addTableColumn:column];
    }
    [self.results reloadData];
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table { return self.rows.count; }
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSUInteger index = column.identifier.integerValue;
    NSArray *values = self.rows[row];
    if (index >= values.count) return nil;
    id value = values[index];
    NSString *text = value == NSNull.null ? @"NULL" : [value description];
    NSTextField *label = SSLabelField(text, 12, NSFontWeightRegular, value == NSNull.null ? NSColor.secondaryLabelColor : NSColor.labelColor);
    label.selectable = YES;
    return label;
}
- (void)save:(id)sender {
    NSString *failure = self.commit ? self.commit(@{}) : nil;
    if (failure) {
        self.message.stringValue = failure;
        self.message.hidden = NO;
    } else [self finish];
}
@end

void SSOpenQuery(NSWindow *parent, NSString *path, NSString *sql) {
    SSQuerySheet *sheet = [[SSQuerySheet alloc] init];
    sheet.path = path;
    sheet.query = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
    sheet.query.editable = YES;
    sheet.query.automaticQuoteSubstitutionEnabled = NO;
    sheet.query.string = sql;
    sheet.results = EditorTable(sheet, @[], @"查询结果");
    sheet.results.columnAutoresizingStyle = NSTableViewNoColumnAutoresizing;
    NSScrollView *editor = SSScroll(sheet.query, NO), *results = SSScroll(sheet.results, YES);
    [editor.heightAnchor constraintEqualToConstant:122].active = YES;
    [results.heightAnchor constraintEqualToConstant:239].active = YES;
    NSButton *execute = SSButton(@"执行查询", @"play.fill", sheet, @selector(executeQuery:));
    sheet.status = SSLabelField(@"", 12, NSFontWeightRegular, NSColor.secondaryLabelColor);
    [sheet show:parent title:@"SQLite 数据浏览" content:Form(@[editor,
        SSStack(@[execute, sheet.status], NSUserInterfaceLayoutOrientationHorizontal, 8), results]) width:760];
    [sheet executeQuery:execute];
}

void SSShowStatistics(NSWindow *parent, NSDictionary *data, SSCommit commit) {
    SSQuerySheet *sheet = [[SSQuerySheet alloc] init];
    sheet.commit = commit;
    sheet.saveTitle = @"保存到模型";
    sheet.results = EditorTable(sheet, @[], @"列统计结果");
    sheet.results.columnAutoresizingStyle = NSTableViewNoColumnAutoresizing;
    NSScrollView *scroll = SSScroll(sheet.results, YES);
    [scroll.heightAnchor constraintEqualToConstant:330].active = YES;
    [sheet display:data];
    [sheet show:parent title:@"SQLite 列统计" content:Form(@[scroll]) width:840];
}

@interface SSDataToolSheet : SSQuerySheet
@property NSDictionary *model;
@property BOOL estimate;
@property NSPopUpButton *tableChoice;
@property NSPopUpButton *dialect;
@property NSTextField *rowCount;
@property NSTextField *growth;
@property NSPopUpButton *years;
@property NSTextView *profiles;
@property NSScrollView *profileScroll;
@property NSTextView *script;
- (void)present:(NSWindow *)parent selected:(NSString *)selected;
@end

@implementation SSDataToolSheet
- (void)present:(NSWindow *)parent selected:(NSString *)selected {
    NSMutableArray *tables = [NSMutableArray arrayWithObject:@[@"", @"全部表"]];
    for (NSDictionary *table in SSArray(self.model, @"tables")) [tables addObject:@[table[@"id"], SSLabel(table)]];
    self.tableChoice = Choices(tables, selected ?: @"");
    self.tableChoice.target = self;
    self.tableChoice.action = @selector(updateTableChoice:);
    self.rowCount = Entry(self.estimate ? @"1000" : @"10", @"");
    NSMutableArray *form = [NSMutableArray arrayWithObjects:FormRow(@"表", self.tableChoice), FormRow(@"每表行数", self.rowCount), nil];
    NSMutableArray *buttons = [NSMutableArray arrayWithObject:SSButton(@"更新预览", @"arrow.clockwise", self, @selector(updatePreview:))];
    self.status = SSLabelField(@"", 12, NSFontWeightRegular, NSColor.secondaryLabelColor);
    NSScrollView *output = nil;
    if (self.estimate) {
        self.growth = Entry(@"0", @"");
        self.years = Choices(@[@[@"0", @"初始容量"], @[@"1", @"1 年"], @[@"3", @"3 年"], @[@"5", @"5 年"], @[@"10", @"10 年"]], @"0");
        [form addObjectsFromArray:@[FormRow(@"年增长率 %", self.growth), FormRow(@"预测年数", self.years)]];
        self.results = EditorTable(self, @[], @"数据库容量估算");
        self.results.columnAutoresizingStyle = NSTableViewLastColumnOnlyAutoresizingStyle;
        output = SSScroll(self.results, YES);
    } else {
        self.dialect = Choices(SSDialects(), SSString(self.model, @"dialect"));
        self.profiles = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
        self.profiles.editable = YES;
        self.profiles.automaticQuoteSubstitutionEnabled = NO;
        [self.profiles setAccessibilityLabel:@"字段测试值"];
        self.profileScroll = SSScroll(self.profiles, NO);
        [self.profileScroll.heightAnchor constraintEqualToConstant:72].active = YES;
        [form addObjectsFromArray:@[FormRow(@"SQL 方言", self.dialect),
            FormRow(@"字段,值（CSV）", self.profileScroll)]];
        self.script = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
        [self.script setAccessibilityLabel:@"测试数据 SQL"];
        output = SSScroll(self.script, NO);
        for (NSArray *action in @[@[@"保存 SQL…", @"sql"], @[@"保存 CSV…", @"csv"]]) {
            NSButton *button = SSButton(action[0], @"square.and.arrow.down", self, @selector(saveData:));
            button.identifier = action[1];
            [buttons addObject:button];
        }
        [buttons addObject:SSButton(@"写入 SQLite…", @"cylinder", self, @selector(applyData:))];
        [self updateTableChoice:nil];
    }
    [output.heightAnchor constraintEqualToConstant:226].active = YES;
    [buttons addObjectsFromArray:@[FlexibleSpacer(), self.status]];
    [form addObjectsFromArray:@[SSStack(buttons, NSUserInterfaceLayoutOrientationHorizontal, 8), output]];
    [self show:parent title:self.estimate ? @"估算数据库容量" : @"生成测试数据" content:Form(form) width:780];
    if (self.estimate) [self updatePreview:nil];
}
- (void)updateTableChoice:(id)sender {
    self.profiles.string = @"";
    self.profiles.editable = Choice(self.tableChoice).length > 0;
    self.profileScroll.toolTip = self.profiles.editable ? @"每行填写字段标识和值，以逗号分隔。一个字段可填写多行。" : @"选择一张表后可为字段指定值。";
}
- (NSDictionary *)previewWithDialect:(NSString *)dialect {
    [self.window makeFirstResponder:nil];
    NSScanner *count = [NSScanner scannerWithString:Trim(self.rowCount.stringValue)];
    NSScanner *rate = [NSScanner scannerWithString:Trim(self.growth.stringValue ?: @"0")];
    NSInteger rows = 0;
    double growth = 0;
    if (![count scanInteger:&rows] || !count.isAtEnd || ![rate scanDouble:&growth] || !rate.isAtEnd) {
        self.message.stringValue = @"请输入有效的行数和增长率。";
        self.message.hidden = NO;
        return nil;
    }
    NSDictionary *options = @{@"tableID":Choice(self.tableChoice), @"rows":@(rows), @"growth":@(growth),
        @"years":@([Choice(self.years) integerValue]), @"profiles":self.profiles.string ?: @""};
    NSError *error = nil;
    NSDictionary *result = SSRun(@{@"command":self.estimate ? @"estimateSize" : @"testData", @"model":self.model,
        @"dialect":dialect ?: Choice(self.dialect), @"dataOptions":options}, &error);
    self.message.hidden = result != nil;
    self.message.stringValue = error.localizedDescription ?: @"";
    if (self.estimate) {
        [self display:result[@"table"]];
        self.status.stringValue = @"";
    } else {
        self.script.string = SSString(result[@"dataPreview"], @"script");
        self.status.stringValue = result ? [NSString stringWithFormat:@"%@ 行", result[@"dataPreview"][@"rows"]] : @"";
    }
    return result[@"dataPreview"];
}
- (void)updatePreview:(id)sender { [self previewWithDialect:nil]; }
- (void)saveData:(NSButton *)sender {
    NSDictionary *preview = [self previewWithDialect:nil];
    if (!preview) return;
    NSString *format = sender.identifier;
    NSString *content = SSString(preview, [format isEqual:@"csv"] ? @"csv" : @"script");
    if (!content.length) {
        self.message.stringValue = @"请选择一张表以导出 CSV。";
        self.message.hidden = NO;
        return;
    }
    NSSavePanel *panel = [NSSavePanel savePanel];
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:format] ?: UTTypeData];
    panel.nameFieldStringValue = [@"测试数据" stringByAppendingPathExtension:format];
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSError *error = nil;
        if (![content writeToURL:panel.URL atomically:YES encoding:NSUTF8StringEncoding error:&error]) SSShowError(self.window, error);
    }];
}
- (void)applyData:(NSButton *)sender {
    for (NSMenuItem *item in self.dialect.itemArray) if ([item.representedObject isEqual:@"sqlite"]) [self.dialect selectItem:item];
    NSString *script = SSString([self previewWithDialect:@"sqlite"], @"script");
    if (!script.length) return;
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.prompt = @"写入测试数据";
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:@"sqlite"] ?: UTTypeData,
        [UTType typeWithFilenameExtension:@"sqlite3"] ?: UTTypeData, [UTType typeWithFilenameExtension:@"db"] ?: UTTypeData];
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSString *path = panel.URL.path;
        sender.enabled = NO;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            NSError *error = nil;
            NSDictionary *result = SSRun(@{@"command":@"applySQLite", @"path":path, @"value":script}, &error);
            dispatch_async(dispatch_get_main_queue(), ^{
                sender.enabled = YES;
                self.message.hidden = result != nil;
                self.message.stringValue = error.localizedDescription ?: @"";
                if (result) self.status.stringValue = @"已写入";
            });
        });
    }];
}
- (void)save:(id)sender { [self finish]; }
@end

void SSShowDataTool(NSWindow *parent, NSDictionary *model, NSString *selectedTable, BOOL estimate) {
    SSDataToolSheet *sheet = [[SSDataToolSheet alloc] init];
    sheet.model = model;
    sheet.estimate = estimate;
    [sheet present:parent selected:selectedTable];
}

static NSDictionary<NSString *, NSString *> *GraphClasses(NSString *kind) {
    NSDictionary *common = @{@"Package":@"Packages"};
    NSDictionary *definitions = @{
        @"cdm":@{@"Entity":@"Entities", @"EntityAttribute":@"Attributes", @"DataItem":@"DataItems",
            @"Identifier":@"Identifiers", @"Domain":@"Domains", @"Relationship":@"Relationships",
            @"Association":@"Associations", @"AssociationLink":@"AssociationLinks", @"ConceptualDiagram":@"ConceptualDiagrams"},
        @"ldm":@{@"Entity":@"Entities", @"EntityAttribute":@"Attributes", @"Identifier":@"Identifiers",
            @"Domain":@"Domains", @"Relationship":@"Relationships", @"LogicalDiagram":@"LogicalDiagrams"},
        @"bpm":@{@"Process":@"Processes", @"Start":@"Starts", @"End":@"Ends", @"Decision":@"Decisions",
            @"ProcessStart":@"ProcessStarts", @"ProcessEnd":@"ProcessEnds", @"Synchronization":@"Synchronizations",
            @"Resource":@"Resources",
            @"Flow":@"Flows", @"MessageFlow":@"MessageFlows", @"OrganizationUnit":@"OrganizationUnits",
            @"MessageFormat":@"MessageFormats", @"BusinessProcessDiagram":@"BusinessProcessDiagrams"},
        @"eam":@{@"OrganizationUnit":@"OrganizationUnits", @"Person":@"People", @"Role":@"Roles",
            @"ArchitectureArea":@"ArchitectureAreas", @"Site":@"Sites", @"BusinessFunction":@"BusinessFunctions",
            @"Process":@"Processes", @"BusinessFlow":@"BusinessFlows", @"Program":@"Programs", @"Project":@"Projects",
            @"Initiative":@"Initiatives",
            @"Phase":@"Phases", @"Goal":@"Goals", @"Impact":@"Impacts", @"Fulfillment":@"Fulfillments",
            @"RoleAssociation":@"RoleAssociations", @"EnterpriseApplication":@"EnterpriseApplications",
            @"System":@"Systems", @"Application":@"Applications", @"Database":@"Databases",
            @"ApplicationService":@"ApplicationServices", @"BusinessService":@"BusinessServices",
            @"Component":@"Components", @"Form":@"Forms", @"Document":@"Documents", @"ReportDocument":@"ReportDocuments",
            @"Contract":@"Contracts", @"Operation":@"Operations", @"ETLJob":@"ETLJobs", @"ApplicationLink":@"ApplicationLinks",
            @"Network":@"Networks", @"HardwareServer":@"HardwareServers", @"SoftwareServer":@"SoftwareServers",
            @"Workstation":@"Workstations", @"MobileDevice":@"MobileDevices", @"NetworkNode":@"NetworkNodes",
            @"DeploymentInstance":@"DeploymentInstances", @"InfrastructureLink":@"InfrastructureLinks",
            @"OrganizationChartDiagram":@"OrganizationChartDiagrams",
            @"BusinessCommunicationDiagram":@"BusinessCommunicationDiagrams", @"ProcessMapDiagram":@"ProcessMapDiagrams",
            @"CityPlanningDiagram":@"CityPlanningDiagrams", @"ServiceOrientedDiagram":@"ServiceOrientedDiagrams",
            @"ApplicationArchitectureDiagram":@"ApplicationArchitectureDiagrams",
            @"TechnologyInfrastructureDiagram":@"TechnologyInfrastructureDiagrams",
            @"TimelineDiagram":@"TimelineDiagrams", @"RoleAssociationDiagram":@"RoleAssociationDiagrams"},
        @"oom":@{@"Class":@"Classes", @"Interface":@"Interfaces", @"Attribute":@"Attributes", @"Operation":@"Operations",
            @"Parameter":@"Parameters", @"Port":@"Ports", @"Part":@"Parts", @"Dependency":@"Dependencies", @"UseCaseAssociation":@"UseCaseAssociations",
            @"Actor":@"Actors", @"UseCase":@"UseCases", @"UMLObject":@"Model.Objects", @"Message":@"Messages",
            @"Activity":@"Activities", @"State":@"States", @"Component":@"Components", @"Node":@"Nodes",
            @"Association":@"Associations", @"Generalization":@"Generalizations", @"Realization":@"Realizations",
            @"ClassDiagram":@"ClassDiagrams", @"UseCaseDiagram":@"UseCaseDiagrams", @"ObjectDiagram":@"ObjectDiagrams",
            @"SequenceDiagram":@"SequenceDiagrams", @"ActivityDiagram":@"ActivityDiagrams", @"StatechartDiagram":@"StatechartDiagrams",
            @"ComponentDiagram":@"ComponentDiagrams", @"DeploymentDiagram":@"DeploymentDiagrams"},
        @"xsm":@{@"Element":@"Model.Items", @"Attribute":@"Attributes", @"ComplexType":@"Model.Items",
            @"SimpleType":@"Model.Items", @"Group":@"Model.Items", @"XMLDiagram":@"XsmDiagrams",
            @"GroupParticle":@"Group", @"AttributeGroup":@"Model.Items", @"Any":@"GroupParticle.Items",
            @"Import":@"Externals", @"Include":@"Externals", @"Redefine":@"Externals", @"Restriction":@"Derivation",
            @"Extension":@"Derivation", @"ComplexContent":@"Type.Content", @"SimpleContent":@"Type.Content",
            @"EnumerationFacet":@"Facets", @"PatternFacet":@"Facets", @"Key":@"Constraints",
            @"Unique":@"Constraints", @"KeyRef":@"Constraints", @"Selector":@"Selector", @"Field":@"Fields",
            @"Annotation":@"Annotation", @"Documentation":@"Annotation.Items", @"XmlNamespace":@"XmlNamespaces",
            @"Notation":@"Model.Items", @"Entity":@"Model.Items"},
        @"dmm":@{@"Database":@"Databases", @"Server":@"Servers", @"XMLDocument":@"XMLDocuments",
            @"ReplicationProcess":@"ReplicationProcesses", @"DataConnection":@"DataConnections",
            @"DataConnectionGroup":@"DataConnectionGroups", @"Publication":@"Publications",
            @"Article":@"Articles", @"ArticleColumn":@"ArticleColumns", @"Subscription":@"Subscriptions",
            @"Procedure":@"Procedures", @"EventScript":@"EventScripts", @"User":@"Users",
            @"ProcessConnection":@"ProcessConnections", @"DataInput":@"DataInputs", @"DataOutput":@"DataOutputs",
            @"DataFlow":@"DataFlows", @"DataStructureColumn":@"DataStructureColumns",
            @"TransformationProcess":@"TransformationProcesses", @"DataTransformationTask":@"DataTransformationTasks",
            @"DataQueryExecution":@"DataQueryExecutions", @"TransformationParameter":@"TransformationParameters",
            @"TransformationStart":@"TransformationStarts", @"TransformationTaskExecution":@"TransformationTaskExecutions",
            @"TransformationDecision":@"TransformationDecisions", @"TransformationSynchronization":@"TransformationSynchronizations",
            @"TransformationEnd":@"TransformationEnds", @"ControlFlow":@"ControlFlows",
            @"DataMovementDiagram":@"DataMovementDiagrams", @"DataTransformationDiagram":@"DataTransformationDiagrams",
            @"TransformationControlFlowDiagram":@"TransformationControlFlowDiagrams"},
        @"rqm":@{@"Requirement":@"Requirements", @"User":@"Users", @"GlossaryTerm":@"Glossary",
            @"RequirementsDocumentView":@"DocumentViews", @"RequirementsTraceabilityMatrix":@"TraceabilityMatrices",
            @"RequirementsUserAllocationMatrix":@"UserAllocationMatrices"},
        @"fem":@{@"ExtendedObject":@"ExtendedObjects", @"ExtendedLink":@"ExtendedLinks", @"FileObject":@"Files", @"FreeDiagram":@"FreeDiagrams"},
        @"prj":@{@"ModelDocument":@"ModelsAndFiles", @"DependencyLink":@"DependencyLinks", @"ProjectDiagram":@"ProjectDiagrams"},
    };
    NSMutableDictionary *result = [common mutableCopy];
    [result addEntriesFromDictionary:definitions[kind] ?: @{}];
    return result;
}

static NSString *GraphClassLabel(NSString *kind) {
    return @{@"Entity":@"实体", @"EntityAttribute":@"实体属性", @"DataItem":@"数据项", @"Identifier":@"标识符",
             @"Domain":@"域", @"Relationship":@"关系", @"Association":@"关联", @"Inheritance":@"继承",
             @"InheritanceLink":@"继承子实体", @"Start":@"开始", @"End":@"结束", @"Decision":@"网关",
             @"ProcessStart":@"开始", @"ProcessEnd":@"结束", @"Synchronization":@"同步",
             @"Resource":@"资源", @"ResourceFlow":@"资源分配",
             @"OrganizationUnit":@"组织单元", @"Person":@"人员", @"Role":@"角色", @"ArchitectureArea":@"架构区域",
             @"Site":@"站点", @"BusinessFunction":@"业务功能", @"BusinessFlow":@"业务流", @"Process":@"业务流程",
             @"Program":@"计划", @"Project":@"项目", @"Initiative":@"举措", @"Phase":@"阶段", @"Goal":@"目标",
             @"Impact":@"影响关系", @"Fulfillment":@"目标达成关系", @"RoleAssociation":@"角色关联", @"EnterpriseApplication":@"企业应用",
             @"System":@"系统", @"Application":@"应用", @"ApplicationService":@"应用服务",
             @"BusinessService":@"业务服务", @"Component":@"组件", @"Form":@"表单", @"Document":@"文档",
             @"ReportDocument":@"报告文档", @"Contract":@"合同", @"ETLJob":@"ETL 作业",
             @"ApplicationLink":@"应用链接", @"Network":@"网络", @"HardwareServer":@"硬件服务器",
             @"SoftwareServer":@"软件服务器", @"Workstation":@"工作站", @"MobileDevice":@"移动设备",
             @"NetworkNode":@"网络节点", @"DeploymentInstance":@"部署实例", @"InfrastructureLink":@"基础设施链接",
             @"OrganizationChartDiagram":@"组织结构图", @"BusinessCommunicationDiagram":@"业务沟通图",
             @"ProcessMapDiagram":@"流程地图", @"CityPlanningDiagram":@"城市规划图",
             @"ServiceOrientedDiagram":@"面向服务图", @"ApplicationArchitectureDiagram":@"应用架构图",
             @"TechnologyInfrastructureDiagram":@"技术基础设施图", @"TimelineDiagram":@"时间线图",
             @"RoleAssociationDiagram":@"角色关联图",
             @"Flow":@"顺序流", @"MessageFlow":@"消息流", @"Class":@"类",
             @"Interface":@"接口", @"Attribute":@"属性", @"Operation":@"操作", @"Parameter":@"参数",
             @"Actor":@"参与者", @"UseCase":@"用例", @"Generalization":@"泛化", @"Realization":@"实现",
             @"Dependency":@"依赖", @"UseCaseAssociation":@"用例关联", @"Port":@"端口", @"Part":@"部件",
             @"Element":@"元素", @"ComplexType":@"复杂类型", @"SimpleType":@"简单类型", @"Requirement":@"需求",
             @"GroupParticle":@"元素组合", @"AttributeGroup":@"属性组", @"Import":@"导入", @"Include":@"包含",
             @"Redefine":@"重定义", @"Restriction":@"限制", @"Extension":@"扩展", @"XmlNamespace":@"命名空间",
             @"Package":@"包", @"ExtendedObject":@"自定义对象", @"ExtendedLink":@"自定义连线", @"ModelDocument":@"模型文档",
             @"Database":@"数据库", @"Server":@"服务器", @"ReplicationProcess":@"复制过程", @"DataConnection":@"数据连接",
             @"DataConnectionGroup":@"数据连接组", @"Publication":@"发布", @"Article":@"文章", @"ArticleColumn":@"文章列",
             @"Subscription":@"订阅", @"Procedure":@"过程", @"EventScript":@"事件脚本", @"User":@"用户",
             @"ProcessConnection":@"过程连接", @"DataInput":@"数据输入", @"DataOutput":@"数据输出", @"DataFlow":@"数据流",
             @"DataStructureColumn":@"数据结构列", @"TransformationProcess":@"转换过程", @"DataTransformationTask":@"数据转换任务",
             @"DataQueryExecution":@"数据查询执行", @"TransformationParameter":@"转换参数", @"TransformationStart":@"转换开始",
             @"TransformationTaskExecution":@"转换任务执行", @"TransformationDecision":@"转换决策",
             @"TransformationSynchronization":@"转换同步", @"TransformationEnd":@"转换结束", @"ControlFlow":@"控制流"}[kind] ?: kind;
}

@interface SSGraphSheet : SSEditSheet <NSTextFieldDelegate, NSTableViewDataSource, NSTableViewDelegate>
@property NSDictionary *graph;
@property NSDictionary *glossary;
@property NSDictionary *original;
@property NSPopUpButton *kind;
@property NSPopUpButton *parentObject;
@property NSPopUpButton *endpoint1;
@property NSPopUpButton *endpoint2;
@property NSPopUpButton *owner;
@property NSView *ownerRow;
@property NSPopUpButton *manager;
@property NSView *managerRow;
@property NSArray<NSDictionary *> *memberCandidates;
@property NSTableView *members;
@property NSView *membersRow;
@property NSPopUpButton *domain;
@property NSPopUpButton *dataItem;
@property NSTextField *name;
@property NSTextField *code;
@property NSTextField *dataType;
@property NSTextField *cardinality1;
@property NSTextField *cardinality2;
@property NSTextField *comment;
@property NSTextField *location;
@property NSButton *mandatory;
@property NSButton *generateEntity;
@property NSView *generateEntityRow;
@property NSString *preferredParent;
@property NSArray<NSDictionary *> *allObjects;
@property NSDictionary<NSString *, NSString *> *classes;
@property NSString *xmlFormat;
@property BOOL uml;
@property BOOL simulation;
@property BOOL dmm;
@property BOOL eam;
@property NSString *dmmLinkRole1;
@property NSString *dmmLinkRole2;
@property NSStackView *specificForm;
@property NSDictionary<NSString *, NSTextField *> *specificFields;
@property NSView *endpointRow;
- (void)present:(NSWindow *)parent;
@end

@implementation SSGraphSheet
- (void)updateEntityGeneration:(id)sender {
    self.generateEntityRow.hidden = ![Choice(self.kind) isEqual:@"Entity"];
    BOOL barkerParent = NO;
    if ([SSString(self.graph, @"inheritanceNotation") isEqual:@"barker"] && SSString(self.original, @"id").length) {
        for (NSDictionary *object in self.allObjects) {
            if ([object[@"class"] isEqual:@"Inheritance"] &&
                [SSString(SSArray(object[@"references"], @"ParentEntity").firstObject, @"id") isEqual:self.original[@"id"]]) {
                barkerParent = YES;
                break;
            }
        }
    }
    self.generateEntity.enabled = !barkerParent;
    if (barkerParent) self.generateEntity.state = NSControlStateValueOff;
}

- (NSArray *)choicesWithFilter:(BOOL (^)(NSDictionary *))filter empty:(NSString *)empty {
    NSMutableArray *rows = [NSMutableArray array];
    if (empty.length) [rows addObject:@[@"", empty]];
    for (NSDictionary *object in self.allObjects) {
        if ([object[@"id"] isEqual:self.original[@"id"]] || !filter(object)) continue;
        NSString *label = [NSString stringWithFormat:@"%@ · %@", SSGraphName(object), GraphClassLabel(object[@"class"])];
        [rows addObject:@[object[@"id"], label]];
    }
    return rows;
}
- (NSPopUpButton *)linkPicker:(NSString *)role filter:(BOOL (^)(NSDictionary *))filter {
    NSArray *refs = SSArray(self.original[@"references"], role);
    return Choices([self choicesWithFilter:filter empty:@"无"], SSString(refs.firstObject, @"id"));
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)tableView {
    return tableView == self.members ? self.memberCandidates.count : 0;
}
- (NSView *)tableView:(NSTableView *)tableView viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    if (tableView != self.members || row < 0 || (NSUInteger)row >= self.memberCandidates.count) return nil;
    return SSLabelField(SSGraphName(self.memberCandidates[(NSUInteger)row]), 12, NSFontWeightRegular, NSColor.labelColor);
}
- (void)updateSpecificFields:(id)sender {
    NSString *kind = Choice(self.kind);
    NSArray *fields;
    if (self.uml) {
        NSArray *member = @[@[@"DataType", @"数据类型"], @[@"Visibility", @"可见性 (+、−、#、*)"],
            @[@"Multiplicity", @"多重性"], @[@"DefaultValue", @"默认值"]];
        NSArray *roles = @[@[@"RoleAName", @"A 端角色"], @[@"RoleAMultiplicity", @"A 端多重性"],
            @[@"RoleBName", @"B 端角色"], @[@"RoleBMultiplicity", @"B 端多重性"]];
        fields = @{
            @"Attribute":member, @"Part":member, @"Port":member,
            @"Parameter":@[@[@"Parameter.DataType", @"数据类型"], @[@"ParameterType", @"方向 (I、O、IO)"],
                @[@"Multiplicity", @"多重性"], @[@"DefaultValue", @"默认值"]],
            @"Operation":@[@[@"ReturnType", @"返回类型"], @[@"UML.ReturnMultiplicity", @"返回多重性"],
                @[@"Visibility", @"可见性 (+、−、#、*)"]],
            @"Association":roles, @"UseCaseAssociation":roles,
            @"Class":@[@[@"Stereotype", @"构造型"], @[@"Visibility", @"可见性 (+、−、#、*)"]],
            @"Interface":@[@[@"Visibility", @"可见性 (+、−、#、*)"]],
            @"Dependency":@[@[@"Stereotype", @"构造型"]]
        }[kind];
        BOOL edge = [@[@"Association", @"UseCaseAssociation", @"Generalization", @"Realization", @"Dependency"] containsObject:kind];
        self.endpointRow.hidden = !edge;
    } else if (self.simulation) {
        NSString *simType = SSString(self.original[@"attributes"], @"SIMUL8.Type");
        NSArray *work = @[@[@"SIMUL8.OperationA", @"处理时间参数 1"], @[@"SIMUL8.OperationB", @"处理时间参数 2"],
            @[@"SIMUL8.Capacity", @"并行工位"], @[@"SIMUL8.Priority", @"资源优先级"]];
        fields = @{
            @"BusinessProcessDiagram":@[@[@"SIMUL8.SimulationRunningTime", @"统计周期"],
                @[@"SIMUL8.TimeUnitCode", @"时间单位 (0 秒至 3 天)"], @[@"SIMUL8.FinanceCurrencySymbol", @"币种"]],
            @"Process": [simType isEqual:@"Storage Area"] ?
                @[@[@"SIMUL8.Capacity", @"队列容量"], @[@"SIMUL8.Initial", @"初始件数"], @[@"SIMUL8.MinWait", @"最少等待时间"]] : work,
            @"ProcessStart":@[@[@"SIMUL8.ArrivalA", @"到达间隔参数 1"], @[@"SIMUL8.ArrivalB", @"到达间隔参数 2"]],
            @"ProcessEnd":@[@[@"SIMUL8.Capacity", @"退出件数上限"]],
            @"Resource":@[@[@"SIMUL8.Capacity", @"可用数量"], @[@"SIMUL8.CostUnit", @"单位成本"]],
            @"ResourceFlow":@[@[@"SIMUL8.ResourceMinNumber", @"最少资源数"], @[@"SIMUL8.ResourceMaxNumber", @"最多资源数"]],
            @"Flow":@[@[@"SIMUL8.Percent", @"路由概率 (0–1)"]]
        }[kind];
        BOOL editableEndpoints = [kind isEqual:@"Flow"];
        self.endpointRow.hidden = !editableEndpoints;
    } else if (self.dmm) {
        fields = @{
            @"Server":@[@[@"ServerType", @"服务器类型"], @[@"HostName", @"主机地址"], @[@"PortNumber", @"端口"], @[@"InstanceName", @"实例名"]],
            @"ReplicationProcess":@[@[@"ReplicationType", @"复制类型"], @[@"Description", @"说明"]],
            @"DataConnection":@[@[@"AccessType", @"访问类型"], @[@"Role", @"角色"], @[@"DataSourceName", @"数据源名称"], @[@"ServerAddress", @"服务器地址"], @[@"PortNumber", @"端口"], @[@"UserName", @"用户名"], @[@"ConnectionOrder", @"连接顺序"], @[@"IsStandbyConnection", @"备用连接"]],
            @"DataConnectionGroup":@[@[@"ConnectionMode", @"连接模式"], @[@"FailoverPolicy", @"故障切换策略"]],
            @"Publication":@[@[@"PublicationType", @"发布类型"], @[@"ReplicateDDL", @"复制 DDL"]],
            @"Article":@[@[@"PrimaryTableName", @"主表名称"], @[@"ReplicationDefinitionName", @"复制定义名"], @[@"ColumnReplication", @"列复制模式"], @[@"PrimaryKey", @"主键"], @[@"SearchableColumns", @"可搜索列"], @[@"WhereClause", @"过滤条件"], @[@"RemoteTableName", @"远程表名"]],
            @"ArticleColumn":@[@[@"ReplicationColumnName", @"复制列名"], @[@"SourceColumnCode", @"源列标识"], @[@"DataType", @"数据类型"], @[@"ColumnMode", @"列模式"]],
            @"Subscription":@[@[@"Materialize", @"物化"], @[@"SubscriptionType", @"订阅类型"]],
            @"Procedure":@[@[@"FunctionReplicationDefinitionName", @"函数复制定义名"], @[@"PrimaryFunctionName", @"主端函数名"], @[@"ReplicateFunctionName", @"目标端函数名"], @[@"Parameters", @"参数"], @[@"SearchableParameters", @"可搜索参数"], @[@"WhereClause", @"过滤条件"]],
            @"EventScript":@[@[@"Event", @"事件"], @[@"Script", @"脚本"]],
            @"User":@[@[@"UserName", @"用户名"], @[@"Role", @"角色"]],
            @"ProcessConnection":@[@[@"ConnectionType", @"连接类型"], @[@"Direction", @"方向"]],
            @"DataInput":@[@[@"SourceObjectID", @"源对象标识"], @[@"SourceObjectType", @"源对象类型"]],
            @"DataOutput":@[@[@"TargetObjectCode", @"目标对象标识"], @[@"TargetObjectType", @"目标对象类型"]],
            @"DataFlow":@[@[@"FlowType", @"数据流类型"], @[@"Transformation", @"转换表达式"]],
            @"DataStructureColumn":@[@[@"DataType", @"数据类型"], @[@"SourceColumnCode", @"源列标识"], @[@"TargetColumnCode", @"目标列标识"], @[@"Transformation", @"转换表达式"]],
            @"TransformationProcess":@[@[@"ProcessType", @"过程类型"], @[@"SourceObjectCode", @"源对象"], @[@"SourceObjectType", @"源对象类型"], @[@"TargetObjectCode", @"目标对象"], @[@"TargetObjectType", @"目标对象类型"]],
            @"DataTransformationTask":@[@[@"TaskType", @"任务类型"], @[@"ExecutionMode", @"执行模式"], @[@"Condition", @"条件"]],
            @"DataQueryExecution":@[@[@"ActionType", @"动作类型"], @[@"Script", @"查询脚本"], @[@"ExecutionMode", @"执行模式"]],
            @"TransformationParameter":@[@[@"DataType", @"数据类型"], @[@"DefaultValue", @"默认值"], @[@"Expression", @"表达式"]],
            @"TransformationStart":@[@[@"Result", @"结果"]],
            @"TransformationEnd":@[@[@"Result", @"结果"]],
            @"TransformationTaskExecution":@[@[@"ExecutionMode", @"执行模式"], @[@"RetryCount", @"重试次数"]],
            @"TransformationDecision":@[@[@"DecisionType", @"决策类型"], @[@"Condition", @"条件"]],
            @"TransformationSynchronization":@[@[@"SynchronizationType", @"同步类型"]],
            @"ControlFlow":@[@[@"FlowType", @"控制流类型"], @[@"Condition", @"条件"]]
        }[kind];
        self.endpointRow.hidden = self.dmmLinkRole1.length == 0 && self.dmmLinkRole2.length == 0;
    } else if (self.eam) {
        fields = @{
            @"Program":@[@[@"StartDate", @"开始日期"], @[@"EndDate", @"结束日期"],
                @[@"Status", @"状态"], @[@"Progress", @"进度"], @[@"ITCapitalExpenditure", @"IT 资本支出"],
                @[@"ITOperatingExpenditure", @"IT 运营支出"], @[@"BusinessExpenditure", @"业务支出"]],
            @"Initiative":@[@[@"StartDate", @"开始日期"], @[@"EndDate", @"结束日期"],
                @[@"Status", @"状态"], @[@"Progress", @"进度"], @[@"ITCapitalExpenditure", @"IT 资本支出"],
                @[@"ITOperatingExpenditure", @"IT 运营支出"], @[@"BusinessExpenditure", @"业务支出"]],
            @"Project":@[@[@"StartDate", @"开始日期"], @[@"EndDate", @"结束日期"],
                @[@"Status", @"状态"], @[@"Progress", @"进度"], @[@"ITCapitalExpenditure", @"IT 资本支出"],
                @[@"ITOperatingExpenditure", @"IT 运营支出"], @[@"BusinessExpenditure", @"业务支出"]],
            @"Phase":@[@[@"StartDate", @"开始日期"], @[@"EndDate", @"结束日期"], @[@"Status", @"状态"]],
            @"Goal":@[@[@"TargetDate", @"目标日期"], @[@"Status", @"状态"], @[@"Priority", @"优先级"]],
            @"Impact":@[@[@"ImpactLevel", @"影响程度"], @[@"Description", @"说明"]],
            @"Fulfillment":@[@[@"FulfillmentPercentage", @"达成百分比"], @[@"Description", @"说明"]],
            @"RoleAssociation":@[@[@"AssociationType", @"关联类型"]],
            @"Process":@[@[@"ReusedProcess", @"复用流程"]]
        }[kind];
        self.ownerRow.hidden = ![@[@"Program", @"Project", @"Initiative", @"Phase"] containsObject:kind];
        self.managerRow.hidden = ![@[@"Person", @"OrganizationUnit"] containsObject:kind];
        self.membersRow.hidden = ![kind isEqual:@"OrganizationUnit"];
        self.endpointRow.hidden = ![@[@"BusinessFlow", @"ApplicationLink", @"InfrastructureLink", @"RoleAssociation",
            @"Impact", @"Fulfillment"] containsObject:kind];
    } else {
        BOOL dtd = [self.xmlFormat isEqual:@"dtd"], xdr = [self.xmlFormat isEqual:@"xdr"];
        fields = @{
        @"Element": dtd ? @[@[@"DTDContent", @"内容模型"]] :
            @[@[@"TypeName", @"类型"], @[@"ReferenceName", @"引用"], @[@"MinOccurs", @"最小次数"], @[@"MaxOccurs", @"最大次数"]],
        @"Attribute": @[@[@"TypeName", @"类型"], @[@"Use", @"使用方式"], @[@"Attribute.DefaultValue", @"默认值"]],
        @"GroupParticle": @[@[@"GroupParticle.GroupType", @"组合方式"], @[@"MinOccurs", @"最小次数"], @[@"MaxOccurs", @"最大次数"]],
        @"Group": @[@[@"ReferenceName", @"引用"], @[@"MinOccurs", @"最小次数"], @[@"MaxOccurs", @"最大次数"]],
        @"AttributeGroup": @[@[@"ReferenceName", @"引用"]],
        @"Entity": @[@[@"DTDDefinition", @"声明"]],
        @"Notation": dtd ? @[@[@"DTDDefinition", @"声明"]] : @[@[@"PublicURI", @"公共标识"], @[@"SystemURI", @"系统标识"]],
        @"Import": @[@[@"SchemaLocation", @"模式位置"], @[@"Import.Namespace", @"命名空间"]],
        @"Include": @[@[@"SchemaLocation", @"模式位置"]],
        @"Redefine": @[@[@"SchemaLocation", @"模式位置"]],
        @"Restriction": @[@[@"BaseTypeName", @"基础类型"]],
        @"Extension": @[@[@"BaseTypeName", @"基础类型"]],
        @"EnumerationFacet": @[@[@"Facet.Value", @"枚举值"]],
        @"PatternFacet": @[@[@"Facet.Value", @"正则表达式"]],
        @"KeyRef": @[@[@"Refer", @"引用键"]],
        @"Field": @[@[@"XPath", @"XPath"]], @"Selector": @[@[@"XPath", @"XPath"]],
        @"Documentation": @[@[@"AnnotationItem.Content", @"说明"], @[@"Source", @"来源"]],
        @"XmlNamespace": @[@[@"Prefix", @"前缀"], @[@"Uri", @"URI"]],
        @"Any": @[@[@"Namespace", @"命名空间"], @[@"ProcessContents", @"验证方式"]],
        }[kind];
        if (xdr && [@[@"Element", @"Attribute"] containsObject:kind]) {
            fields = [fields arrayByAddingObject:@[@"XDRDataType", @"数据类型"]];
        }
    }
    for (NSView *view in self.specificForm.arrangedSubviews.copy) {
        [self.specificForm removeArrangedSubview:view];
        [view removeFromSuperview];
    }
    NSMutableDictionary *controls = [NSMutableDictionary dictionary];
    for (NSArray *definition in fields) {
        NSString *value = SSString(self.original[@"attributes"], definition[0]);
        if (!value.length && [definition[0] isEqual:@"Parameter.DataType"]) value = SSString(self.original[@"attributes"], @"DataType");
        NSTextField *control = Entry(value, @"");
        NSView *row = FormRow(definition[1], control);
        controls[definition[0]] = control;
        [self.specificForm addArrangedSubview:row];
        [row.widthAnchor constraintEqualToAnchor:self.specificForm.widthAnchor].active = YES;
    }
    self.specificFields = controls;
}
- (void)present:(NSWindow *)parent {
    NSArray *objects = SSArray(self.graph, @"objects");
    self.allObjects = [objects filteredArrayUsingPredicate:[NSPredicate predicateWithBlock:^BOOL(NSDictionary *o, NSDictionary *bindings) {
        return ![@[@"Symbols", @"BPMNDetails"] containsObject:SSString(o, @"collection")] &&
            ![@[@"DTDDeclaration", @"SchemaExtension"] containsObject:SSString(o, @"class")];
    }]];
    self.classes = GraphClasses(SSString(self.graph, @"kind"));
    self.uml = [self.graph[@"kind"] isEqual:@"oom"];
    self.dmm = [self.graph[@"kind"] isEqual:@"dmm"];
    self.eam = [self.graph[@"kind"] isEqual:@"eam"];
    if ([self.graph[@"kind"] isEqual:@"xsm"]) {
        NSString *target = SSString(self.graph, @"target");
        self.xmlFormat = [target hasPrefix:@"Document Type Definition"] ? @"dtd" : ([target hasPrefix:@"XML-Data Reduced"] ? @"xdr" : @"xsd");
        NSArray *allowed = [self.xmlFormat isEqual:@"dtd"] ? @[@"Element", @"Attribute", @"Entity", @"Notation"] :
            ([self.xmlFormat isEqual:@"xdr"] ? @[@"Element", @"Attribute", @"GroupParticle", @"Documentation", @"XmlNamespace"] : nil);
        if (allowed) {
            NSMutableDictionary *classes = [NSMutableDictionary dictionary];
            for (NSString *key in allowed) classes[key] = self.classes[key];
            self.classes = classes;
        }
    }
    NSString *objectClass = SSString(self.original, @"class");
    NSMutableArray *kinds = [NSMutableArray array];
    for (NSString *type in [(self.classes.allKeys) sortedArrayUsingSelector:@selector(localizedStandardCompare:)]) {
        [kinds addObject:@[type, GraphClassLabel(type)]];
    }
    if (objectClass.length) kinds = [NSMutableArray arrayWithObject:@[objectClass, GraphClassLabel(objectClass)]];
    NSString *defaultType = @{@"cdm":@"Entity", @"ldm":@"Entity", @"bpm":@"Process", @"eam":@"EnterpriseApplication",
        @"oom":@"Class", @"xsm":@"Element", @"dmm":@"Database", @"rqm":@"Requirement", @"fem":@"ExtendedObject", @"prj":@"ModelDocument"}[self.graph[@"kind"]];
    self.kind = Choices(kinds, objectClass.length ? objectClass : defaultType);
    NSString *parentID = SSString(self.original, @"parentID");
    if (!parentID.length) parentID = self.preferredParent;
    self.parentObject = Choices([self choicesWithFilter:^BOOL(NSDictionary *o) {
        NSString *type = o[@"class"];
        if (self.dmm) {
            return [@[@"Model", @"Package", @"DataMovementDiagram", @"DataTransformationDiagram", @"TransformationControlFlowDiagram",
                      @"ReplicationProcess", @"DataConnection", @"DataConnectionGroup", @"Publication", @"Article", @"TransformationProcess",
                      @"DataTransformationTask", @"DataQueryExecution", @"TransformationStart", @"TransformationEnd"] containsObject:type]
                || [o[@"id"] isEqual:parentID];
        }
        if (self.eam) {
            return [@[@"Model", @"Package", @"Program", @"Project", @"Phase", @"Goal", @"Process", @"ProcessMapDiagram",
                @"BusinessFunction", @"OrganizationUnit", @"ArchitectureArea", @"Site", @"System", @"EnterpriseApplication",
                @"Application", @"Database", @"Component", @"ApplicationService", @"BusinessService", @"Network", @"HardwareServer",
                @"SoftwareServer", @"Workstation", @"MobileDevice", @"NetworkNode"] containsObject:type] || [o[@"id"] isEqual:parentID];
        }
        return [@[@"Model", @"Project", @"Package", @"Entity", @"Identifier", @"Class", @"Interface", @"Process", @"ComplexType",
             @"Program", @"Initiative", @"Phase", @"Goal", @"ProcessMapDiagram",
                  @"Element", @"Group", @"GroupParticle", @"SimpleType", @"SimpleContent", @"ComplexContent",
                  @"Attribute", @"AttributeGroup", @"Annotation", @"Restriction", @"Extension", @"Key", @"KeyRef", @"Unique",
                  @"DTDAttributeList", @"Requirement", @"TransformationProcess", @"BusinessFunction", @"OrganizationUnit",
                  @"Operation", @"Component", @"Node", @"UseCase"] containsObject:type]
            || [o[@"id"] isEqual:parentID];
    } empty:@""], parentID);
    NSDictionary *attrs = self.original[@"attributes"];
    NSString *name = [objectClass isEqual:@"Requirement"] ? SSString(attrs, @"Requirement.Title") : @"";
    self.name = Entry(name.length ? name : SSString(attrs, @"Name"), @"");
    self.name.delegate = self;
    if (self.glossary) self.name.toolTip = @"按 Esc 查看术语表中的标准名称。";
    self.code = Entry(SSString(attrs, @"Code"), @"");
    self.comment = Entry(SSString(attrs, [objectClass isEqual:@"Requirement"] ? @"Description" : @"Comment"), @"");
    if (self.xmlFormat || self.uml || self.simulation || self.dmm || self.eam) {
        self.specificForm = Form(@[]);
        self.kind.target = self;
        self.kind.action = @selector(updateSpecificFields:);
        NSMutableArray *rows = [NSMutableArray arrayWithArray:@[FormRow(@"类型", self.kind),
            FormRow(@"所属对象", self.parentObject), FormRow(@"显示名", self.name), FormRow(@"标识", self.code)]];
        if (self.uml || self.simulation) {
            BOOL (^endpoint)(NSDictionary *) = ^BOOL(NSDictionary *o) {
                if (self.simulation) {
                    return [@[@"Process", @"ProcessStart", @"ProcessEnd", @"Decision", @"Synchronization"] containsObject:o[@"class"]];
                }
                return [@[@"Class", @"Interface", @"Component", @"Node", @"Actor", @"UseCase", @"UMLObject", @"Package"] containsObject:o[@"class"]];
            };
            self.endpoint1 = [self linkPicker:@"Object1" filter:endpoint];
            self.endpoint2 = [self linkPicker:@"Object2" filter:endpoint];
            NSString *label = self.simulation ? @"终点 / 起点" : @"关系端点";
            self.endpointRow = FormRow(label, SSStack(@[self.endpoint1, self.endpoint2], NSUserInterfaceLayoutOrientationHorizontal, 9));
            [rows addObject:self.endpointRow];
        } else if (self.dmm) {
            NSString *kind = SSString(self.original, @"class");
            NSArray *roles = @{
                @"DataFlow":@[@"Object1", @"Object2"], @"ControlFlow":@[@"Object1", @"Object2"],
                @"ProcessConnection":@[@"Object1", @"Object2"], @"Subscription":@[@"Publication", @"DataConnection"],
                @"Publication":@[@"DataConnection"], @"Article":@[@"Publication"], @"Procedure":@[@"Publication"],
                @"DataTransformationTask":@[@"Process"], @"DataQueryExecution":@[@"Task"], @"TransformationParameter":@[@"Task"],
                @"TransformationTaskExecution":@[@"Task"], @"DataInput":@[@"Database"], @"DataOutput":@[@"Database"],
                @"DataConnection":@[@"DataConnectionGroup"]
            }[kind];
            self.dmmLinkRole1 = roles.firstObject;
            self.dmmLinkRole2 = roles.count > 1 ? roles[1] : @"";
            BOOL (^filter)(NSDictionary *) = ^BOOL(NSDictionary *candidate) {
                NSString *candidateClass = candidate[@"class"];
                if ([candidate[@"id"] isEqual:self.original[@"id"]]) return NO;
                if ([self.dmmLinkRole1 isEqual:@"DataConnectionGroup"] || [self.dmmLinkRole2 isEqual:@"DataConnectionGroup"]) {
                    return [candidateClass isEqual:@"DataConnectionGroup"];
                }
                if ([self.dmmLinkRole1 isEqual:@"DataConnection"] || [self.dmmLinkRole2 isEqual:@"DataConnection"]) {
                    return [candidateClass isEqual:@"DataConnection"];
                }
                if ([self.dmmLinkRole1 isEqual:@"Publication"] || [self.dmmLinkRole2 isEqual:@"Publication"]) {
                    return [candidateClass isEqual:@"Publication"];
                }
                if ([self.dmmLinkRole1 isEqual:@"Task"] || [self.dmmLinkRole2 isEqual:@"Task"]) {
                    return [candidateClass isEqual:@"DataTransformationTask"];
                }
                return ![candidateClass isEqual:@"Model"] && ![candidateClass hasSuffix:@"Diagram"];
            };
            if (self.dmmLinkRole1.length) self.endpoint1 = [self linkPicker:self.dmmLinkRole1 filter:filter];
            if (self.dmmLinkRole2.length) self.endpoint2 = [self linkPicker:self.dmmLinkRole2 filter:filter];
            NSMutableArray *pickers = [NSMutableArray array];
            if (self.endpoint1) [pickers addObject:self.endpoint1];
            if (self.endpoint2) [pickers addObject:self.endpoint2];
            if (pickers.count) {
                self.endpointRow = FormRow(@"关联对象", SSStack(pickers, NSUserInterfaceLayoutOrientationHorizontal, 9));
                [rows addObject:self.endpointRow];
            }
        } else if (self.eam) {
            BOOL (^allEAMObjects)(NSDictionary *) = ^BOOL(NSDictionary *candidate) {
                return ![candidate[@"class"] hasSuffix:@"Diagram"] &&
                    ![@[@"Model", @"Package", @"Impact", @"Fulfillment", @"RoleAssociation"] containsObject:candidate[@"class"]];
            };
            NSString *firstID = SSString(SSArray(self.original[@"references"], @"Object1").firstObject, @"id");
            NSString *secondID = SSString(SSArray(self.original[@"references"], @"Object2").firstObject, @"id");
            NSString *relationClass = SSString(self.original, @"class");
            BOOL (^plan)(NSDictionary *) = ^BOOL(NSDictionary *candidate) {
                return [@[@"Program", @"Project", @"Initiative", @"Phase"] containsObject:candidate[@"class"]];
            };
            BOOL (^asset)(NSDictionary *) = ^BOOL(NSDictionary *candidate) {
                NSString *type = candidate[@"class"];
                return allEAMObjects(candidate) && !plan(candidate) &&
                    ![@[@"Phase", @"Goal", @"Person", @"OrganizationUnit", @"Role"] containsObject:type];
            };
            BOOL (^rolePlayer)(NSDictionary *) = ^BOOL(NSDictionary *candidate) {
                return [@[@"Person", @"OrganizationUnit", @"Role"] containsObject:candidate[@"class"]];
            };
            BOOL (^firstEndpoint)(NSDictionary *) = ^BOOL(NSDictionary *candidate) {
                if ([candidate[@"id"] isEqual:firstID]) return YES;
                if ([relationClass isEqual:@"Impact"] || [relationClass isEqual:@"Fulfillment"]) return plan(candidate);
                if ([relationClass isEqual:@"RoleAssociation"]) return asset(candidate);
                return allEAMObjects(candidate);
            };
            BOOL (^secondEndpoint)(NSDictionary *) = ^BOOL(NSDictionary *candidate) {
                if ([candidate[@"id"] isEqual:secondID]) return YES;
                if ([relationClass isEqual:@"Impact"]) return asset(candidate);
                if ([relationClass isEqual:@"Fulfillment"]) return [candidate[@"class"] isEqual:@"Goal"];
                if ([relationClass isEqual:@"RoleAssociation"]) return rolePlayer(candidate);
                return allEAMObjects(candidate);
            };
            self.endpoint1 = [self linkPicker:@"Object1" filter:firstEndpoint];
            self.endpoint2 = [self linkPicker:@"Object2" filter:secondEndpoint];
            self.endpointRow = FormRow(@"关联对象", SSStack(@[self.endpoint1, self.endpoint2], NSUserInterfaceLayoutOrientationHorizontal, 9));
            self.owner = [self linkPicker:@"Owner" filter:^BOOL(NSDictionary *candidate) {
                return [@[@"Person", @"Role", @"OrganizationUnit"] containsObject:candidate[@"class"]];
            }];
            self.ownerRow = FormRow(@"负责人", self.owner);
            self.manager = [self linkPicker:@"Manager" filter:^BOOL(NSDictionary *candidate) {
                return [candidate[@"class"] isEqual:@"Person"];
            }];
            self.manager.accessibilityLabel = @"经理";
            self.managerRow = FormRow(@"经理", self.manager);
            self.memberCandidates = [self.allObjects filteredArrayUsingPredicate:
                [NSPredicate predicateWithFormat:@"class == %@", @"Person"]];
            self.members = EditorTable(self, @[@[@"person", @"组织成员", @478]], @"组织单元成员");
            self.members.allowsMultipleSelection = YES;
            NSScrollView *membersScroll = SSScroll(self.members, YES);
            [membersScroll.heightAnchor constraintEqualToConstant:124].active = YES;
            self.membersRow = FormRow(@"成员", membersScroll);
            NSMutableIndexSet *selectedPeople = [NSMutableIndexSet indexSet];
            NSArray *existingMembers = SSArray(self.original[@"references"], @"People");
            for (NSUInteger index = 0; index < self.memberCandidates.count; index++) {
                NSString *personID = SSString(self.memberCandidates[index], @"id");
                if ([existingMembers filteredArrayUsingPredicate:
                    [NSPredicate predicateWithFormat:@"id == %@", personID]].count) {
                    [selectedPeople addIndex:index];
                }
            }
            [self.members reloadData];
            [self.members selectRowIndexes:selectedPeople byExtendingSelection:NO];
            [rows addObjectsFromArray:@[self.ownerRow, self.managerRow, self.membersRow, self.endpointRow]];
        }
        [rows addObjectsFromArray:@[self.specificForm, FormRow(@"备注", self.comment)]];
        NSView *content = Form(rows);
        [self updateSpecificFields:nil];
        BOOL existing = SSString(self.original, @"id").length > 0;
        NSString *title = self.uml ? (existing ? @"编辑 UML 对象" : @"新建 UML 对象") :
            (existing ? @"编辑 XML 对象" : @"新建 XML 对象");
        if (self.simulation) title = existing ? @"编辑仿真对象" : @"新建仿真对象";
        if (self.dmm) title = existing ? @"编辑数据移动对象" : @"新建数据移动对象";
        if (self.eam) title = existing ? @"编辑企业架构对象" : @"新建企业架构对象";
        [self show:parent title:title content:content width:640];
        return;
    }
    self.dataType = Entry(SSString(attrs, @"DataType"), @"");
    self.location = Entry(SSString(attrs, @"URL"), @"");
    self.cardinality1 = Entry(SSString(attrs, @"Entity1ToEntity2RoleCardinality"), @"0..n");
    self.cardinality2 = Entry(SSString(attrs, @"Entity2ToEntity1RoleCardinality"), @"1..1");
    self.mandatory = [NSButton checkboxWithTitle:@"必填" target:nil action:nil];
    self.mandatory.state = [SSString(attrs, @"BaseAttribute.Mandatory") isEqual:@"1"] ? NSControlStateValueOn : NSControlStateValueOff;
    BOOL (^endpoint)(NSDictionary *) = ^BOOL(NSDictionary *o) {
        return ![@[@"Model", @"Project", @"TargetModel", @"EntityAttribute", @"DataItem", @"Domain"] containsObject:o[@"class"]];
    };
    self.endpoint1 = [self linkPicker:@"Object1" filter:endpoint];
    self.endpoint2 = [self linkPicker:@"Object2" filter:endpoint];
    self.domain = [self linkPicker:@"Domain" filter:^BOOL(NSDictionary *o) { return [o[@"class"] isEqual:@"Domain"]; }];
    self.dataItem = [self linkPicker:@"DataItem" filter:^BOOL(NSDictionary *o) { return [o[@"class"] isEqual:@"DataItem"]; }];
    NSView *edge = SSStack(@[self.endpoint1, self.endpoint2], NSUserInterfaceLayoutOrientationHorizontal, 9);
    NSView *cardinality = SSStack(@[self.cardinality1, self.cardinality2], NSUserInterfaceLayoutOrientationHorizontal, 9);
    NSView *fields = SSStack(@[self.dataType, self.mandatory], NSUserInterfaceLayoutOrientationHorizontal, 9);
    NSMutableArray *rows = [NSMutableArray arrayWithArray:@[FormRow(@"类型", self.kind), FormRow(@"所属对象", self.parentObject),
        FormRow(@"显示名", self.name), FormRow(@"标识", self.code), FormRow(@"数据类型", fields),
        FormRow(@"域", self.domain), FormRow(@"数据项", self.dataItem), FormRow(@"关系端点", edge), FormRow(@"基数", cardinality)]];
    if ([@[@"cdm", @"ldm"] containsObject:self.graph[@"kind"]]) {
        self.generateEntity = [NSButton checkboxWithTitle:@"为此实体生成物理表" target:nil action:nil];
        NSString *generated = SSString(attrs, @"Generated");
        self.generateEntity.state = !generated.length || generated.boolValue ? NSControlStateValueOn : NSControlStateValueOff;
        self.generateEntityRow = FormRow(@"PDM 生成", self.generateEntity);
        self.kind.target = self;
        self.kind.action = @selector(updateEntityGeneration:);
        [rows addObject:self.generateEntityRow];
        [self updateEntityGeneration:nil];
    }
    [rows addObjectsFromArray:@[FormRow(@"关联文件 URL", self.location),
        FormRow([objectClass isEqual:@"Requirement"] ? @"描述" : @"备注", self.comment)]];
    [self show:parent title:SSString(self.original, @"id").length ? @"编辑模型对象" : @"新建模型对象"
        content:Form(rows) width:636];
}
- (void)updateLink:(NSMutableDictionary *)links role:(NSString *)role picker:(NSPopUpButton *)picker {
    NSString *idValue = Choice(picker);
    if (!idValue.length) {
        [links removeObjectForKey:role];
        return;
    }
    NSDictionary *target = SSRow(self.allObjects, idValue);
    links[role] = @[@{@"id":idValue, @"class":target[@"class"]}];
}
- (NSArray<NSString *> *)control:(NSControl *)control textView:(NSTextView *)textView completions:(NSArray<NSString *> *)words
             forPartialWordRange:(NSRange)range indexOfSelectedItem:(NSInteger *)index {
    return self.glossary && control == self.name ? GlossaryCompletions(self.glossary, textView, range) : words;
}
- (void)save:(id)sender {
    [self.window makeFirstResponder:nil];
    NSString *kind = Choice(self.kind);
    NSString *name = Trim(self.name.stringValue), *code = Trim(self.code.stringValue);
    if (!name.length && !code.length && (!self.xmlFormat || [@[@"Element", @"Attribute", @"Entity", @"Notation"] containsObject:kind])) {
        if (self.xmlFormat && (Trim(self.specificFields[@"ReferenceName"].stringValue).length ||
            ([self.xmlFormat isEqual:@"xdr"] && Trim(self.specificFields[@"TypeName"].stringValue).length))) {
            name = Trim(self.specificFields[@"ReferenceName"].stringValue).length ? Trim(self.specificFields[@"ReferenceName"].stringValue) : Trim(self.specificFields[@"TypeName"].stringValue);
        } else {
            self.message.stringValue = @"请输入显示名或标识。";
            self.message.hidden = NO;
            return;
        }
    }
    NSMutableDictionary *object = [self.original mutableCopy];
    if (!object[@"id"]) object[@"id"] = NSUUID.UUID.UUIDString;
    object[@"class"] = kind;
    NSString *parent = Choice(self.parentObject);
    NSString *parentClass = SSString(SSRow(self.allObjects, parent), @"class");
    NSString *collection = SSString(self.original, @"collection");
    if (!collection.length) collection = self.classes[kind] ?: @"ExtendedObjects";
    if (self.uml) {
        BOOL classifier = [@[@"Class", @"Interface", @"Component", @"Node"] containsObject:parentClass];
        BOOL member = [@[@"Attribute", @"Port", @"Part", @"Operation"] containsObject:kind];
        if ((member && !classifier) || ([kind isEqual:@"Parameter"] && ![parentClass isEqual:@"Operation"])) {
            self.message.stringValue = member ? @"请选择所属的分类器。" : @"请选择参数所属的操作。";
            self.message.hidden = NO;
            return;
        }
        if ([@[@"Class", @"Interface"] containsObject:kind]) {
            collection = classifier ? [@"Inner" stringByAppendingString:self.classes[kind]] : self.classes[kind];
        }
    }
    if ([kind isEqual:@"EntityAttribute"]) collection = @"Attributes";
    if ([kind isEqual:@"EntityAttribute"] || [kind isEqual:@"Identifier"]) {
        if (![parentClass isEqual:@"Entity"]) {
            self.message.stringValue = @"实体属性和标识符需要选择所属实体。";
            self.message.hidden = NO;
            return;
        }
    }
    object[@"collection"] = collection;
    object[@"parentID"] = parent;
    NSMutableDictionary *attrs = [object[@"attributes"] mutableCopy] ?: [NSMutableDictionary dictionary];
    attrs[@"Name"] = name.length ? name : code;
    attrs[@"Code"] = code.length ? code : name;
    if (self.xmlFormat || self.uml || self.simulation || self.dmm || self.eam) {
        if (self.comment.stringValue.length || attrs[@"Comment"]) attrs[@"Comment"] = Trim(self.comment.stringValue);
        NSMutableDictionary *links = [object[@"references"] mutableCopy] ?: [NSMutableDictionary dictionary];
        NSDictionary *roles = self.uml ? @{@"DataType":@[@"ObjectDataType", @"DataTypeObject"],
            @"Parameter.DataType":@[@"ObjectDataType", @"DataTypeObject"], @"ReturnType":@[@"ObjectReturnType", @"ReturnTypeObject"]} :
            @{@"TypeName":@[@"Type"], @"ReferenceName":@[@"Reference"], @"BaseTypeName":@[@"BaseType"]};
        for (NSString *key in self.specificFields) {
            NSString *text = Trim(self.specificFields[key].stringValue);
            if ([key isEqual:@"Visibility"] && [text isEqual:@"−"]) text = @"-";
            if (roles[key] && ![text isEqual:SSString(attrs, key)]) {
                [links removeObjectsForKeys:roles[key]];
                [attrs removeObjectForKey:[NSString stringWithFormat:@"UML.%@Href", key]];
                [attrs removeObjectForKey:[NSString stringWithFormat:@"UML.%@HrefKind", key]];
            }
            if (text.length || attrs[key] || [key isEqual:@"Facet.Value"]) attrs[key] = text;
        }
        if (self.dmm && self.dmmLinkRole1.length) [self updateLink:links role:self.dmmLinkRole1 picker:self.endpoint1];
        if (self.dmm && self.dmmLinkRole2.length) [self updateLink:links role:self.dmmLinkRole2 picker:self.endpoint2];
        if (self.eam && self.ownerRow && !self.ownerRow.hidden) [self updateLink:links role:@"Owner" picker:self.owner];
        if (self.eam && self.managerRow && !self.managerRow.hidden) [self updateLink:links role:@"Manager" picker:self.manager];
        if (self.eam && self.membersRow && !self.membersRow.hidden) {
            NSMutableArray *members = [NSMutableArray array];
            [self.members.selectedRowIndexes enumerateIndexesUsingBlock:^(NSUInteger index, BOOL *stop) {
                NSDictionary *person = self.memberCandidates[index];
                [members addObject:@{@"id":person[@"id"], @"class":person[@"class"]}];
            }];
            if (members.count) links[@"People"] = members;
            else [links removeObjectForKey:@"People"];
        }
        if (!self.dmm && self.endpointRow && !self.endpointRow.hidden) {
            [self updateLink:links role:@"Object1" picker:self.endpoint1];
            [self updateLink:links role:@"Object2" picker:self.endpoint2];
        }
        object[@"attributes"] = attrs;
        object[@"references"] = links;
        NSString *error = self.commit(object);
        if (!error) [self finish];
        else { self.message.stringValue = error; self.message.hidden = NO; }
        return;
    }
    if ([kind isEqual:@"Requirement"]) attrs[@"Requirement.Title"] = attrs[@"Name"];
    for (NSArray *entry in @[@[[kind isEqual:@"Requirement"] ? @"Description" : @"Comment", self.comment], @[@"DataType", self.dataType], @[@"URL", self.location],
        @[@"Entity1ToEntity2RoleCardinality", self.cardinality1], @[@"Entity2ToEntity1RoleCardinality", self.cardinality2]]) {
        NSString *text = Trim([(NSTextField *)entry[1] stringValue]);
        if (text.length || attrs[entry[0]]) attrs[entry[0]] = text;
    }
    if ([kind isEqual:@"EntityAttribute"] || attrs[@"BaseAttribute.Mandatory"]) {
        attrs[@"BaseAttribute.Mandatory"] = self.mandatory.state == NSControlStateValueOn ? @"1" : @"0";
    }
    if (self.generateEntity.enabled && [kind isEqual:@"Entity"]) {
        if (self.generateEntity.state == NSControlStateValueOff) attrs[@"Generated"] = @"0";
        else [attrs removeObjectForKey:@"Generated"];
    }
    object[@"attributes"] = attrs;
    NSMutableDictionary *links = [object[@"references"] mutableCopy] ?: [NSMutableDictionary dictionary];
    [self updateLink:links role:@"Object1" picker:self.endpoint1];
    [self updateLink:links role:@"Object2" picker:self.endpoint2];
    [self updateLink:links role:@"Domain" picker:self.domain];
    [self updateLink:links role:@"DataItem" picker:self.dataItem];
    object[@"references"] = links;
    NSString *error = self.commit(object);
    if (error) {
        self.message.stringValue = error;
        self.message.hidden = NO;
    } else [self finish];
}
@end

void SSEditGraphObject(NSWindow *parent, NSDictionary *model, NSDictionary *object, NSString *selected, SSCommit commit) {
    SSGraphSheet *sheet = [[SSGraphSheet alloc] init];
    sheet.graph = model[@"graph"];
    sheet.simulation = [SSString(model[@"source"], @"format") isEqual:@"SIMUL8 XS8"];
    sheet.glossary = model[@"glossary"];
    sheet.original = object ?: @{};
    sheet.preferredParent = selected.length ? selected : SSString(sheet.graph, @"rootID");
    sheet.commit = commit;
    [sheet present:parent];
}

static NSString *InheritanceAttribute(NSString *name) {
    return [@"BaseLogicalInheritance." stringByAppendingString:name];
}

static BOOL InheritanceOption(NSDictionary *attributes, NSString *name, BOOL defaultValue) {
    NSString *value = SSString(attributes, InheritanceAttribute(name));
    if (!value.length) value = SSString(attributes, name);
    return value.length ? value.boolValue : defaultValue;
}

@interface SSInheritanceSheet : SSEditSheet <NSTableViewDataSource, NSTableViewDelegate>
@property NSDictionary *original;
@property NSArray<NSDictionary *> *entities;
@property NSTableView *children;
@property NSPopUpButton *supertype;
@property NSPopUpButton *generation;
@property NSButton *complete;
@property NSButton *exclusive;
@property NSButton *inheritAll;
@property NSTextField *name;
@property NSTextField *code;
@property NSTextField *comment;
@property NSTextField *discriminators;
@property BOOL barker;
@end

@implementation SSInheritanceSheet
- (NSInteger)numberOfRowsInTableView:(NSTableView *)tableView { return self.entities.count; }

- (BOOL)tableView:(NSTableView *)tableView shouldSelectRow:(NSInteger)row {
    return ![SSString(self.entities[(NSUInteger)row], @"id") isEqual:Choice(self.supertype)];
}

- (NSView *)tableView:(NSTableView *)tableView viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSDictionary *entity = self.entities[(NSUInteger)row];
    BOOL selectedParent = [SSString(entity, @"id") isEqual:Choice(self.supertype)];
    return SSLabelField(SSGraphName(entity), 13, NSFontWeightRegular,
        selectedParent ? NSColor.tertiaryLabelColor : NSColor.labelColor);
}

- (void)updateParent:(id)sender {
    NSString *parentID = Choice(self.supertype);
    NSUInteger parent = [self.entities indexOfObjectPassingTest:^BOOL(NSDictionary *entity, NSUInteger index, BOOL *stop) {
        return [SSString(entity, @"id") isEqual:parentID];
    }];
    NSMutableIndexSet *selection = [self.children.selectedRowIndexes mutableCopy];
    if (parent != NSNotFound) [selection removeIndex:parent];
    [self.children reloadData];
    [self.children selectRowIndexes:selection byExtendingSelection:NO];
}

- (void)updateGeneration:(id)sender {
    BOOL parentOnly = [Choice(self.generation) isEqual:@"parent"];
    self.inheritAll.enabled = !self.barker && !parentOnly;
    self.discriminators.enabled = !self.barker && parentOnly;
}

- (void)present:(NSWindow *)parent graph:(NSDictionary *)graph selected:(NSString *)selected {
    NSArray *objects = SSArray(graph, @"objects");
    self.barker = [SSString(graph, @"inheritanceNotation") isEqual:@"barker"];
    self.entities = [objects filteredArrayUsingPredicate:[NSPredicate predicateWithFormat:@"class == 'Entity'"]];
    NSDictionary *attributes = self.original[@"attributes"];
    NSString *idValue = SSString(self.original, @"id");
    NSString *parentID = SSString(SSArray(self.original[@"references"], @"ParentEntity").firstObject, @"id");
    if (!parentID.length) parentID = selected;
    NSMutableArray *entityChoices = [NSMutableArray arrayWithObject:@[@"", @"选择父实体"]];
    NSMutableSet *childrenIDs = [NSMutableSet set];
    NSMutableArray<NSString *> *discriminatorCodes = [NSMutableArray array];
    if (idValue.length) {
        for (NSDictionary *object in objects) {
            if ([object[@"class"] isEqual:@"InheritanceLink"] &&
                [SSString(SSArray(object[@"references"], @"Object1").firstObject, @"id") isEqual:idValue]) {
                [childrenIDs addObject:SSString(SSArray(object[@"references"], @"Object2").firstObject, @"id")];
            }
            if ([SSString(object, @"parentID") isEqual:idValue] &&
                [SSString(object, @"class") isEqual:@"EntityAttribute"] &&
                [SSString(object, @"collection") isEqual:@"Attributes"]) {
                NSString *code = SSString(object[@"attributes"], @"Code");
                if (!code.length) {
                    NSString *item = SSString(SSArray(object[@"references"], @"DataItem").firstObject, @"id");
                    code = SSString(SSRow(objects, item)[@"attributes"], @"Code");
                }
                if (code.length) [discriminatorCodes addObject:code];
            }
        }
    }
    NSMutableIndexSet *selectedRows = [NSMutableIndexSet indexSet];
    [self.entities enumerateObjectsUsingBlock:^(NSDictionary *entity, NSUInteger index, BOOL *stop) {
        NSString *entityID = SSString(entity, @"id");
        NSString *code = SSString(entity[@"attributes"], @"Code");
        NSString *name = SSGraphName(entity);
        [entityChoices addObject:@[entityID, code.length && ![code isEqual:name] ?
            [NSString stringWithFormat:@"%@ · %@", name, code] : name]];
        if ([childrenIDs containsObject:entityID]) [selectedRows addIndex:index];
    }];
    self.name = Entry(SSString(attributes, @"Name"), @"");
    self.code = Entry(SSString(attributes, @"Code"), @"");
    self.comment = Entry(SSString(attributes, @"Comment"), @"");
    self.discriminators = Entry([discriminatorCodes componentsJoinedByString:@", "], @"如 IS_PERIODICAL，多个标识以逗号分隔");
    self.supertype = Choices(entityChoices, parentID);
    self.supertype.target = self;
    self.supertype.action = @selector(updateParent:);
    self.children = EditorTable(self, @[@[@"entity", @"选择一个或多个子实体", @410]], @"子实体");
    self.children.allowsMultipleSelection = YES;
    [self.children reloadData];
    [self.children selectRowIndexes:selectedRows byExtendingSelection:NO];
    NSScrollView *list = SSScroll(self.children, YES);
    [list.heightAnchor constraintEqualToConstant:132].active = YES;
    NSDictionary *parentEntity = SSRow(self.entities, Choice(self.supertype));
    BOOL generatesParent = InheritanceOption(attributes, @"ParentGenerated", YES);
    BOOL generatesChildren = InheritanceOption(attributes, @"ChildrenGenerated", YES);
    NSString *strategy = generatesParent ? (generatesChildren ? @"both" : @"parent") : @"children";
    if (self.barker) strategy = @"children";
    self.generation = Choices(@[@[@"both", @"生成父表和子表"], @[@"parent", @"只生成父表"], @[@"children", @"只生成子表"]], strategy);
    self.generation.enabled = !self.barker;
    self.generation.target = self;
    self.generation.action = @selector(updateGeneration:);
    self.complete = [NSButton checkboxWithTitle:@"完整继承" target:nil action:nil];
    self.exclusive = [NSButton checkboxWithTitle:@"子实体互斥" target:nil action:nil];
    self.inheritAll = [NSButton checkboxWithTitle:@"继承全部父实体属性" target:nil action:nil];
    self.complete.state = InheritanceOption(attributes, @"Complete", YES) ? NSControlStateValueOn : NSControlStateValueOff;
    self.exclusive.state = InheritanceOption(attributes, @"MutuallyExclusive", NO) ? NSControlStateValueOn : NSControlStateValueOff;
    BOOL parentEnabled = InheritanceOption(parentEntity[@"attributes"], @"Generated", YES);
    self.inheritAll.state = InheritanceOption(attributes, @"InheritAll", !generatesParent || !parentEnabled)
        ? NSControlStateValueOn : NSControlStateValueOff;
    if (self.barker) {
        for (NSButton *option in @[self.complete, self.exclusive, self.inheritAll]) {
            option.state = NSControlStateValueOn;
            option.enabled = NO;
        }
    }
    [self updateGeneration:nil];
    NSView *constraints = SSStack(@[self.complete, self.exclusive], NSUserInterfaceLayoutOrientationHorizontal, 14);
    [self show:parent title:idValue.length ? @"编辑继承" : @"新建继承"
        content:Form(@[FormRow(@"显示名", self.name), FormRow(@"标识", self.code), FormRow(@"父实体", self.supertype),
            FormRow(@"子实体", list), FormRow(@"约束", constraints), FormRow(@"PDM 生成方式", self.generation),
            FormRow(@"子表属性", self.inheritAll), FormRow(@"判别属性", self.discriminators),
            FormRow(@"备注", self.comment)]) width:598];
}

- (void)save:(id)sender {
    [self.window makeFirstResponder:nil];
    NSString *parentID = Choice(self.supertype);
    NSString *name = Trim(self.name.stringValue), *code = Trim(self.code.stringValue);
    NSMutableArray *children = [NSMutableArray array];
    [self.children.selectedRowIndexes enumerateIndexesUsingBlock:^(NSUInteger row, BOOL *stop) {
        [children addObject:SSString(self.entities[row], @"id")];
    }];
    if ((!name.length && !code.length) || !parentID.length || !children.count) {
        self.message.stringValue = @"请填写名称或标识，并选择父实体和子实体。";
        self.message.hidden = NO;
        return;
    }
    NSMutableDictionary *inheritance = [self.original mutableCopy];
    if (!inheritance[@"id"]) inheritance[@"id"] = NSUUID.UUID.UUIDString;
    inheritance[@"class"] = @"Inheritance";
    NSMutableDictionary *attributes = [inheritance[@"attributes"] mutableCopy] ?: [NSMutableDictionary dictionary];
    attributes[@"Name"] = name.length ? name : code;
    attributes[@"Code"] = code.length ? code : name;
    attributes[@"Comment"] = Trim(self.comment.stringValue);
    NSString *mode = Choice(self.generation);
    if (!self.barker) {
        attributes[InheritanceAttribute(@"ParentGenerated")] = [mode isEqual:@"children"] ? @"0" : @"1";
        attributes[InheritanceAttribute(@"ChildrenGenerated")] = [mode isEqual:@"parent"] ? @"0" : @"1";
        attributes[InheritanceAttribute(@"InheritAll")] = self.inheritAll.state == NSControlStateValueOn ? @"1" : @"0";
        attributes[InheritanceAttribute(@"Complete")] = self.complete.state == NSControlStateValueOn ? @"1" : @"0";
        attributes[InheritanceAttribute(@"MutuallyExclusive")] = self.exclusive.state == NSControlStateValueOn ? @"1" : @"0";
    }
    inheritance[@"attributes"] = attributes;
    NSMutableDictionary *references = [inheritance[@"references"] mutableCopy] ?: [NSMutableDictionary dictionary];
    references[@"ParentEntity"] = @[@{@"id":parentID, @"class":@"Entity"}];
    inheritance[@"references"] = references;
    NSMutableDictionary *edit = [@{@"operation":@"inheritance", @"object":inheritance, @"ids":children} mutableCopy];
    if ([mode isEqual:@"parent"]) {
        NSMutableArray *codes = [NSMutableArray array];
        NSCharacterSet *separators = [NSCharacterSet characterSetWithCharactersInString:@",，"];
        for (NSString *token in [self.discriminators.stringValue componentsSeparatedByCharactersInSet:separators]) {
            NSString *code = Trim(token);
            if (code.length) [codes addObject:code];
        }
        edit[@"discriminatorCodes"] = codes;
    }
    NSString *error = self.commit(edit);
    if (error) {
        self.message.stringValue = error;
        self.message.hidden = NO;
    } else [self finish];
}
@end

void SSEditInheritance(NSWindow *parent, NSDictionary *graph, NSDictionary *inheritance, NSString *selectedEntity, SSCommit commit) {
    SSInheritanceSheet *sheet = [[SSInheritanceSheet alloc] init];
    sheet.original = inheritance ?: @{};
    sheet.commit = commit;
    [sheet present:parent graph:graph selected:selectedEntity];
}

@interface SSGenerationSheet : SSEditSheet
@property NSPopUpButton *kind;
@property NSPopUpButton *dialect;
@property NSTextView *typeMap;
@property NSTextField *name;
@property NSTextField *targetName;
@property NSButton *includeViews;
@property(copy) SSCommit updateCommit;
- (void)chooseUpdateTarget:(id)sender;
@end

@implementation SSGenerationSheet
- (void)chooseUpdateTarget:(id)sender {
    NSMutableDictionary *typeMap = [NSMutableDictionary dictionary];
    for (NSString *line in [self.typeMap.string componentsSeparatedByCharactersInSet:NSCharacterSet.newlineCharacterSet]) {
        NSString *text = Trim(line);
        if (!text.length) continue;
        NSRange equals = [text rangeOfString:@"="];
        if (equals.location == NSNotFound || equals.location == 0 || NSMaxRange(equals) == text.length) {
            self.message.stringValue = @"类型映射每行使用 源类型=目标类型。";
            self.message.hidden = NO;
            return;
        }
        typeMap[Trim([text substringToIndex:equals.location])] = Trim([text substringFromIndex:NSMaxRange(equals)]);
    }
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.canChooseFiles = YES;
    panel.canChooseDirectories = NO;
    NSMutableArray *types = [NSMutableArray array];
    for (NSString *extension in @[@"schema", @"pdm"]) {
        UTType *type = [UTType typeWithFilenameExtension:extension];
        if (type) [types addObject:type];
    }
    panel.allowedContentTypes = types;
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSMutableDictionary *options = [NSMutableDictionary dictionaryWithDictionary:@{
            @"kind":Choice(self.kind), @"dialect":Choice(self.dialect), @"includeViews":@(self.includeViews.state == NSControlStateValueOn),
            @"typeMap":typeMap, @"name":Trim(self.name.stringValue), @"targetName":Trim(self.targetName.stringValue),
            @"targetPath":panel.URL.path ?: @""
        }];
        NSWindow *parent = self.window.sheetParent;
        [self finishThen:^{
            NSString *error = self.updateCommit ? self.updateCommit(options) : @"生成更新不可用。";
            if (error.length) SSShowError(parent, SSError(error));
        }];
    }];
}
- (void)save:(id)sender {
    NSMutableDictionary *map = [NSMutableDictionary dictionary];
    for (NSString *line in [self.typeMap.string componentsSeparatedByCharactersInSet:NSCharacterSet.newlineCharacterSet]) {
        NSString *text = Trim(line);
        if (!text.length) continue;
        NSRange equals = [text rangeOfString:@"="];
        if (equals.location == NSNotFound || equals.location == 0 || NSMaxRange(equals) == text.length) {
            self.message.stringValue = @"类型映射每行使用 源类型=目标类型。";
            self.message.hidden = NO;
            return;
        }
        map[Trim([text substringToIndex:equals.location])] = Trim([text substringFromIndex:NSMaxRange(equals)]);
    }
    NSString *error = self.commit(@{@"kind":Choice(self.kind), @"dialect":Choice(self.dialect), @"typeMap":map,
        @"name":Trim(self.name.stringValue), @"targetName":Trim(self.targetName.stringValue),
        @"includeViews":@(self.includeViews.state == NSControlStateValueOn)});
    if (!error) [self finish];
    else {
        self.message.stringValue = error;
        self.message.hidden = NO;
    }
}
@end

void SSChooseGeneration(NSWindow *parent, NSDictionary *model, SSCommit commit, SSCommit updateCommit) {
    SSGenerationSheet *sheet = [[SSGenerationSheet alloc] init];
    sheet.commit = commit;
    sheet.updateCommit = updateCommit;
    sheet.kind = Choices(@[@[@"pdm", @"物理数据模型（PDM）"], @[@"ldm", @"逻辑数据模型（LDM）"], @[@"cdm", @"概念数据模型（CDM）"],
        @[@"dmm", @"数据移动模型（DMM）"]],
        [SSString(model[@"graph"], @"kind") isEqual:@"cdm"] ? @"ldm" : @"pdm");
    sheet.dialect = Choices(SSDialects(), SSString(model, @"dialect"));
    sheet.name = Entry(@"", @"DMM 名称（可留空）");
    sheet.targetName = Entry(@"", @"目标数据库名称（可留空）");
    sheet.includeViews = [NSButton checkboxWithTitle:@"包括视图" target:nil action:nil];
    sheet.includeViews.state = NSControlStateValueOn;
    sheet.typeMap = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
    sheet.typeMap.editable = YES;
    sheet.typeMap.automaticQuoteSubstitutionEnabled = NO;
    NSScrollView *scroll = SSScroll(sheet.typeMap, NO);
    scroll.borderType = NSBezelBorder;
    [scroll.heightAnchor constraintEqualToConstant:98].active = YES;
    NSButton *update = SSButton(@"更新现有生成模型…", @"arrow.triangle.2.circlepath", sheet, @selector(chooseUpdateTarget:));
    [update setAccessibilityLabel:@"更新现有生成模型"];
    [sheet show:parent title:@"生成数据模型" content:Form(@[FormRow(@"目标模型", sheet.kind),
        FormRow(@"PDM 方言", sheet.dialect), FormRow(@"模型名称", sheet.name),
        FormRow(@"目标库名称", sheet.targetName), FormRow(@"选项", sheet.includeViews),
        FormRow(@"类型映射", scroll),
        SSLabelField(@"类型映射可留空。每行可填写一组映射，例如 A30=varchar(50)。", 11, NSFontWeightRegular, NSColor.secondaryLabelColor),
        update,
        SSLabelField(@"可打开保留生成记录的 .schema 文件或 PDMix 导出的 PDM XML。", 11, NSFontWeightRegular, NSColor.secondaryLabelColor)]) width:564];
}

@interface SSPDMMappingSheet : SSEditSheet
@property NSDictionary *sourceModel;
@property NSDictionary *targetModel;
@property NSDictionary *existingMapping;
@property NSPopUpButton *sourceTable;
@property NSPopUpButton *additionalSourceTable;
@property NSPopUpButton *targetTable;
@property NSTextField *sourceSummary;
@property NSButton *removeSourceButton;
@property NSTextField *name;
@property NSTextField *code;
@property NSTextField *query;
@property NSTextField *criteria;
@property NSTextField *joinExpression;
@property NSTextField *groupBy;
@property NSStackView *mappingRows;
@property NSMutableArray<NSString *> *sourceTableIDs;
@property NSMutableArray<NSDictionary *> *columnRows;
- (void)present:(NSWindow *)parent existingMapping:(NSDictionary *)mapping commit:(SSCommit)commit;
@end

@implementation SSPDMMappingSheet
- (NSArray<NSArray<NSString *> *> *)tableChoices:(NSDictionary *)model {
    NSMutableArray *choices = [NSMutableArray array];
    NSArray *tables = [SSArray(model, @"tables") sortedArrayUsingComparator:^NSComparisonResult(NSDictionary *left, NSDictionary *right) {
        return [SSString(left, @"code") localizedStandardCompare:SSString(right, @"code")];
    }];
    for (NSDictionary *table in tables) {
        [choices addObject:@[SSString(table, @"id"), SSLabel(table)]];
    }
    return choices;
}
- (void)selectSourceTable:(id)sender {
	self.sourceTableIDs = [NSMutableArray arrayWithObject:Choice(self.sourceTable)];
	[self updateSourceControls];
    [self rebuildColumnRows];
}
- (NSString *)sourceIdentifierForShortcut:(NSDictionary *)shortcut objectKind:(NSString *)kind {
	NSString *targetID = SSString(shortcut[@"attributes"], @"TargetID");
	NSString *prefix = [kind stringByAppendingString:@":"];
	NSDictionary *objectIDs = self.sourceModel[@"source"][@"objectIDs"];
	for (NSString *identifier in objectIDs) {
		if (![identifier hasPrefix:prefix]) continue;
		NSString *powerDesignerID = SSString(objectIDs, identifier);
		NSString *normalizedTarget = [[targetID stringByTrimmingCharactersInSet:[NSCharacterSet characterSetWithCharactersInString:@"{}"]] uppercaseString];
		NSString *normalizedSource = [[powerDesignerID stringByTrimmingCharactersInSet:[NSCharacterSet characterSetWithCharactersInString:@"{}"]] uppercaseString];
		if ([normalizedTarget isEqual:normalizedSource]) return [identifier substringFromIndex:prefix.length];
	}
	return @"";
}
- (NSDictionary *)existingColumnMappingForTargetColumn:(NSDictionary *)targetColumn {
	for (NSDictionary *object in SSArray(self.targetModel, @"physicalObjects")) {
		if (![SSString(object, @"class") isEqual:@"ColumnMapping"] ||
			![SSString(object, @"parentID") isEqual:SSString(self.existingMapping, @"id")]) continue;
		if ([SSString(SSArray(object[@"references"], @"TargetObject").firstObject, @"id") isEqual:SSString(targetColumn, @"id")]) return object;
	}
	return nil;
}
- (void)selectTargetTable:(id)sender {
    NSDictionary *table = SSRow(SSArray(self.targetModel, @"tables"), Choice(self.targetTable));
    if (self.name.stringValue.length == 0 && table) self.name.placeholderString = [SSString(table, @"name") stringByAppendingString:@" 映射"];
    [self rebuildColumnRows];
}
- (void)rebuildColumnRows {
    for (NSView *row in self.mappingRows.arrangedSubviews) {
        [self.mappingRows removeArrangedSubview:row];
        [row removeFromSuperview];
    }
    self.columnRows = [NSMutableArray array];
    NSDictionary *targetTable = SSRow(SSArray(self.targetModel, @"tables"), Choice(self.targetTable));
	if (!self.sourceTableIDs.count || !targetTable) return;
    NSMutableArray *sourceChoices = [NSMutableArray arrayWithObject:@[@"", @"不映射"]];
	for (NSString *tableID in self.sourceTableIDs) {
		NSDictionary *sourceTable = SSRow(SSArray(self.sourceModel, @"tables"), tableID);
		for (NSDictionary *column in SSArray(sourceTable, @"columns")) {
			NSString *label = [NSString stringWithFormat:@"%@.%@ · %@", SSString(sourceTable, @"code"),
				SSString(column, @"code"), SSString(column, @"name")];
			[sourceChoices addObject:@[SSString(column, @"id"), label]];
		}
    }
    for (NSDictionary *targetColumn in SSArray(targetTable, @"columns")) {
        NSString *targetCode = SSString(targetColumn, @"code");
		NSDictionary *existingColumnMapping = [self existingColumnMappingForTargetColumn:targetColumn];
		NSArray *existingSourceReferences = SSArray(existingColumnMapping[@"references"], @"SourceColumns");
		NSMutableArray<NSString *> *existingSourceIDs = [NSMutableArray array];
		for (NSDictionary *reference in existingSourceReferences) {
			NSDictionary *shortcut = SSRow(SSArray(self.targetModel, @"physicalObjects"), SSString(reference, @"id"));
			NSString *sourceID = [self sourceIdentifierForShortcut:shortcut objectKind:@"c"];
			if (sourceID.length && ![existingSourceIDs containsObject:sourceID]) [existingSourceIDs addObject:sourceID];
		}
		NSString *sourceID = existingSourceIDs.firstObject ?: @"";
		if (!sourceID.length) {
			for (NSString *tableID in self.sourceTableIDs) {
				NSDictionary *sourceTable = SSRow(SSArray(self.sourceModel, @"tables"), tableID);
				for (NSDictionary *sourceColumn in SSArray(sourceTable, @"columns")) {
					if ([SSString(sourceColumn, @"code") caseInsensitiveCompare:targetCode] == NSOrderedSame) {
						sourceID = SSString(sourceColumn, @"id");
						break;
					}
				}
				if (sourceID.length) break;
			}
		}
        NSPopUpButton *source = Choices(sourceChoices, sourceID);
        source.accessibilityLabel = @"源字段";
		NSTextField *expression = Entry(SSString(existingColumnMapping[@"attributes"], @"Expression"), @"转换表达式（可选）");
        expression.accessibilityLabel = @"字段表达式";
        NSTextField *target = SSLabelField([NSString stringWithFormat:@"%@  ·  %@", targetCode, SSString(targetColumn, @"name")],
            12, NSFontWeightRegular, NSColor.labelColor);
        [target.widthAnchor constraintEqualToConstant:190].active = YES;
        NSStackView *row = SSStack(@[target, source, expression], NSUserInterfaceLayoutOrientationHorizontal, 10);
        row.distribution = NSStackViewDistributionFill;
        [self.mappingRows addArrangedSubview:row];
        [row.widthAnchor constraintEqualToAnchor:self.mappingRows.widthAnchor].active = YES;
		[self.columnRows addObject:@{@"targetColumnID":SSString(targetColumn, @"id"), @"source":source,
			@"expression":expression, @"existingSourceColumnIDs":existingSourceIDs,
			@"existingPreferredSourceColumnID":sourceID,
			@"existingExpression":SSString(existingColumnMapping[@"attributes"], @"Expression")}];
    }
}
- (void)updateSourceControls {
	NSMutableArray *names = [NSMutableArray array];
	for (NSString *tableID in self.sourceTableIDs) {
		NSDictionary *table = SSRow(SSArray(self.sourceModel, @"tables"), tableID);
		if (table) [names addObject:SSString(table, @"code")];
	}
	self.sourceSummary.stringValue = [names componentsJoinedByString:@"、"];
	self.removeSourceButton.enabled = self.sourceTableIDs.count > 1;
	[self.additionalSourceTable removeAllItems];
	[self.additionalSourceTable addItemWithTitle:@"选择要添加的源表"];
	self.additionalSourceTable.lastItem.representedObject = @"";
	for (NSArray *choice in [self tableChoices:self.sourceModel]) {
		if ([self.sourceTableIDs containsObject:choice[0]]) continue;
		NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:choice[1] action:nil keyEquivalent:@""];
		item.representedObject = choice[0];
		[self.additionalSourceTable.menu addItem:item];
	}
	self.additionalSourceTable.enabled = self.additionalSourceTable.numberOfItems > 1;
	self.joinExpression.enabled = self.sourceTableIDs.count > 1;
}
- (void)addSourceTable:(id)sender {
	NSString *identifier = Choice(self.additionalSourceTable);
	if (!identifier.length || [self.sourceTableIDs containsObject:identifier]) return;
	[self.sourceTableIDs addObject:identifier];
	[self updateSourceControls];
	[self rebuildColumnRows];
}
- (void)removeLastSourceTable:(id)sender {
	if (self.sourceTableIDs.count <= 1) return;
	[self.sourceTableIDs removeLastObject];
	[self updateSourceControls];
	[self rebuildColumnRows];
}
- (NSArray<NSString *> *)sourceColumnIDsForExpression:(NSString *)expression preferred:(NSString *)preferred {
	NSMutableArray<NSDictionary *> *candidates = [NSMutableArray array];
	NSMutableDictionary<NSString *, NSNumber *> *codeCounts = [NSMutableDictionary dictionary];
	for (NSString *tableID in self.sourceTableIDs) {
		NSDictionary *table = SSRow(SSArray(self.sourceModel, @"tables"), tableID);
		for (NSDictionary *column in SSArray(table, @"columns")) {
			NSString *code = SSString(column, @"code");
			codeCounts[code.lowercaseString] = @(codeCounts[code.lowercaseString].integerValue + 1);
			[candidates addObject:@{@"id":SSString(column, @"id"), @"tableCode":SSString(table, @"code"), @"code":code}];
		}
	}
	NSMutableArray<NSString *> *identifiers = [NSMutableArray array];
	NSMutableSet<NSString *> *used = [NSMutableSet set];
	if (preferred.length) {
		[identifiers addObject:preferred];
		[used addObject:preferred];
	}
	for (NSDictionary *column in candidates) {
		NSString *qualified = [NSString stringWithFormat:@"%@.%@", column[@"tableCode"], column[@"code"]];
		NSString *identifier = column[@"id"];
		if (![used containsObject:identifier] && ExpressionContainsIdentifier(expression, qualified)) {
			[identifiers addObject:identifier];
			[used addObject:identifier];
		}
	}
	for (NSDictionary *column in candidates) {
		NSString *identifier = column[@"id"];
		NSString *code = [column[@"code"] lowercaseString];
		if (![used containsObject:identifier] && codeCounts[code].integerValue == 1 &&
			ExpressionContainsIdentifier(expression, column[@"code"])) {
			[identifiers addObject:identifier];
			[used addObject:identifier];
		}
	}
	return identifiers;
}
- (void)save:(id)sender {
    [self.window makeFirstResponder:nil];
    NSMutableArray *columns = [NSMutableArray array];
    for (NSDictionary *row in self.columnRows) {
        NSPopUpButton *source = row[@"source"];
        NSString *sourceID = Choice(source);
        if (!sourceID.length) continue;
        NSTextField *expression = row[@"expression"];
		NSString *expressionValue = Trim(expression.stringValue);
		NSMutableArray *sourceColumnIDs = [[self sourceColumnIDsForExpression:expressionValue preferred:sourceID] mutableCopy];
		if ([expressionValue isEqual:row[@"existingExpression"]] &&
			[sourceID isEqual:row[@"existingPreferredSourceColumnID"]]) {
			for (NSString *existingSourceID in row[@"existingSourceColumnIDs"]) {
				if (![sourceColumnIDs containsObject:existingSourceID]) [sourceColumnIDs addObject:existingSourceID];
			}
		}
		[columns addObject:@{@"sourceColumnIDs":sourceColumnIDs, @"targetColumnID":row[@"targetColumnID"],
            @"expression":expressionValue}];
    }
    if (!columns.count) {
        self.message.stringValue = @"至少选择一组源字段和目标字段。";
        self.message.hidden = NO;
        return;
    }
    NSDictionary *options = @{
		@"id":SSString(self.existingMapping, @"id"), @"name":Trim(self.name.stringValue), @"code":Trim(self.code.stringValue),
		@"sourceTableID":Choice(self.sourceTable), @"sourceTableIDs":self.sourceTableIDs,
		@"targetTableID":Choice(self.targetTable), @"columns":columns,
        @"query":Trim(self.query.stringValue), @"criteria":Trim(self.criteria.stringValue),
        @"joinExpression":Trim(self.joinExpression.stringValue), @"groupBy":Trim(self.groupBy.stringValue)
    };
    NSString *error = self.commit(options);
    if (!error) [self finish];
    else {
        self.message.stringValue = error;
        self.message.hidden = NO;
    }
}

- (void)present:(NSWindow *)parent existingMapping:(NSDictionary *)mapping commit:(SSCommit)commit {
    self.existingMapping = mapping;
    self.commit = commit;
    NSArray *mappingSources = SSArray(mapping[@"references"], @"Sources");
    self.sourceTableIDs = [NSMutableArray array];
    for (NSDictionary *reference in mappingSources) {
        NSDictionary *shortcut = SSRow(SSArray(self.targetModel, @"physicalObjects"), SSString(reference, @"id"));
        NSString *tableID = [self sourceIdentifierForShortcut:shortcut objectKind:@"t"];
        if (tableID.length && SSRow(SSArray(self.sourceModel, @"tables"), tableID) && ![self.sourceTableIDs containsObject:tableID]) {
            [self.sourceTableIDs addObject:tableID];
        }
    }
    if (mapping.count && self.sourceTableIDs.count != mappingSources.count) {
        NSAlert *alert = [[NSAlert alloc] init];
        alert.messageText = @"无法匹配映射来源表";
        alert.informativeText = @"请打开创建此映射时使用的源 PDM，再编辑映射。";
        [alert beginSheetModalForWindow:parent completionHandler:nil];
        return;
    }
    NSDictionary *attributes = mapping[@"attributes"];
    self.name = Entry(SSString(attributes, @"Name"), @"自动使用目标表名称加“映射”");
    self.code = Entry(SSString(attributes, @"Code"), @"留空时自动生成标识");
    self.query = Entry(SSString(attributes, @"Query"), @"可选的查询 SQL");
    self.criteria = Entry(SSString(attributes, @"Criteria"), @"可选的筛选条件");
    self.joinExpression = Entry(SSString(attributes, @"JoinExpression"), @"多源表连接条件");
    self.groupBy = Entry(SSString(attributes, @"GroupBy"), @"分组字段或表达式");
    NSString *sourceTableID = self.sourceTableIDs.firstObject ?: SSString(SSArray(self.sourceModel, @"tables").firstObject, @"id");
    self.sourceTable = Choices([self tableChoices:self.sourceModel], sourceTableID);
    NSString *targetTableID = mapping.count ? SSString(mapping, @"parentID") :
        SSString(SSArray(self.targetModel, @"tables").firstObject, @"id");
    self.targetTable = Choices([self tableChoices:self.targetModel], targetTableID);
    if (!self.sourceTableIDs.count && Choice(self.sourceTable).length) {
        self.sourceTableIDs = [NSMutableArray arrayWithObject:Choice(self.sourceTable)];
    }
	self.additionalSourceTable = Choices(@[@[@"", @"选择要添加的源表"]], @"");
	self.additionalSourceTable.accessibilityLabel = @"可添加源表";
	self.removeSourceButton = SSButton(@"移除末项", nil, self, @selector(removeLastSourceTable:));
	self.sourceSummary = [NSTextField labelWithString:@""];
	self.sourceSummary.accessibilityLabel = @"已选来源";
    self.sourceTable.target = self;
    self.sourceTable.action = @selector(selectSourceTable:);
    self.targetTable.target = self;
    self.targetTable.action = @selector(selectTargetTable:);
    self.mappingRows = SSStack(@[], NSUserInterfaceLayoutOrientationVertical, 6);
    self.mappingRows.alignment = NSLayoutAttributeLeading;
	NSButton *addSource = SSButton(@"添加", nil, self, @selector(addSourceTable:));
	NSStackView *sourceActions = SSStack(@[self.additionalSourceTable, addSource, self.removeSourceButton],
		NSUserInterfaceLayoutOrientationHorizontal, 8);
    NSScrollView *columnScroll = SSScroll(self.mappingRows, YES);
    columnScroll.borderType = NSBezelBorder;
    [columnScroll.heightAnchor constraintEqualToConstant:240].active = YES;
	[self updateSourceControls];
	[self rebuildColumnRows];
    NSString *title = mapping.count ? @"编辑 PDM 表映射" : @"新建 PDM 表映射";
    [self show:parent title:title content:Form(@[
		FormRow(@"源表", self.sourceTable), FormRow(@"追加来源", sourceActions),
		FormRow(@"已选来源", self.sourceSummary), FormRow(@"目标表", self.targetTable),
        FormRow(@"映射名称", self.name), FormRow(@"映射标识", self.code),
        FormRow(@"查询 SQL", self.query), FormRow(@"筛选条件", self.criteria),
        FormRow(@"连接条件", self.joinExpression), FormRow(@"分组", self.groupBy),
        SSLabelField(@"字段代码相同时会预先配对。可逐列调整源字段和转换表达式。", 11,
            NSFontWeightRegular, NSColor.secondaryLabelColor), columnScroll]) width:850];
}
@end

void SSCreatePDMMapping(NSWindow *parent, NSDictionary *source, NSDictionary *target, SSCommit commit) {
    SSPDMMappingSheet *sheet = [[SSPDMMappingSheet alloc] init];
    sheet.sourceModel = source;
    sheet.targetModel = target;
    [sheet present:parent existingMapping:nil commit:commit];
}

void SSEditPDMMapping(NSWindow *parent, NSDictionary *source, NSDictionary *target, NSDictionary *mapping, SSCommit commit) {
    SSPDMMappingSheet *sheet = [[SSPDMMappingSheet alloc] init];
    sheet.sourceModel = source;
    sheet.targetModel = target;
    [sheet present:parent existingMapping:mapping commit:commit];
}

static NSArray<NSArray<NSString *> *> *ModelChoices(NSArray<NSDictionary *> *models) {
    NSMutableArray *choices = [NSMutableArray arrayWithCapacity:models.count];
    for (NSDictionary *model in models) {
        NSString *kind = SSString(model[@"graph"], @"kind").uppercaseString;
        NSString *label = [NSString stringWithFormat:@"%@ · %@", SSString(model, @"name"), kind.length ? kind : @"PDM"];
        [choices addObject:@[SSString(model, @"documentID"), label]];
    }
    return choices;
}

static NSPopUpButton *AnalysisObjects(NSArray *nodes, NSString *documentID, NSString *objectID) {
    NSPopUpButton *picker = [[NSPopUpButton alloc] initWithFrame:NSZeroRect pullsDown:NO];
    picker.lineBreakMode = NSLineBreakByTruncatingTail;
    for (NSDictionary *node in nodes) {
        NSDictionary *loc = node[@"location"];
        NSString *title = [NSString stringWithFormat:@"%@ · %@", SSString(node, @"model"), SSString(node, @"name")];
        NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:nil keyEquivalent:@""];
        item.representedObject = loc;
        [picker.menu addItem:item];
        if ([loc[@"documentID"] isEqual:documentID] && [loc[@"objectID"] isEqual:objectID]) [picker selectItem:item];
    }
    if (picker.indexOfSelectedItem < 0 && picker.numberOfItems) [picker selectItemAtIndex:0];
    return picker;
}

static NSArray<NSButton *> *ReportChecks(NSArray<NSArray<NSString *> *> *definitions, BOOL checked) {
    NSMutableArray *buttons = [NSMutableArray array];
    for (NSArray<NSString *> *definition in definitions) {
        NSButton *box = [NSButton checkboxWithTitle:definition[1] target:nil action:nil];
        box.identifier = definition[0];
        box.state = checked ? NSControlStateValueOn : NSControlStateValueOff;
        [buttons addObject:box];
    }
    return buttons;
}

static NSArray<NSString *> *CheckedValues(NSArray<NSButton *> *checks) {
    NSMutableArray *values = [NSMutableArray array];
    for (NSButton *check in checks) {
        if (check.state == NSControlStateValueOn) [values addObject:check.identifier];
    }
    return values;
}

@interface SSAnalysisSheet : SSEditSheet <NSTableViewDataSource, NSTableViewDelegate>
@property NSArray<NSDictionary *> *models;
@property NSString *mode;
@property NSString *title;
@property NSPopUpButton *object;
@property NSPopUpButton *direction;
@property NSPopUpButton *depth;
@property NSPopUpButton *ruleAction;
@property NSTextField *ruleName;
@property NSButton *clearRules;
@property NSString *rulePath;
@property NSPopUpButton *from;
@property NSPopUpButton *to;
@property NSPopUpButton *kind;
@property NSPopUpButton *format;
@property NSPopUpButton *scope;
@property NSPopUpButton *section;
@property NSSearchField *filter;
@property NSButton *multi;
@property NSArray<NSButton *> *properties;
@property NSArray<NSString *> *propertyOrder;
@property NSTableView *grid;
@property NSTextField *status;
@property NSArray *sections;
@property NSDictionary *resultTable;
- (void)present:(NSWindow *)parent selected:(NSString *)selected;
@end

@implementation SSAnalysisSheet
- (void)present:(NSWindow *)parent selected:(NSString *)selected {
    self.title = @{@"trace":@"影响与血缘", @"matrix":@"依赖矩阵", @"modelReport":@"模型报告", @"listReport":@"列表报告"}[self.mode];
    NSMutableArray<NSView *> *form = [NSMutableArray array];
    BOOL trace = [self.mode isEqual:@"trace"], matrix = [self.mode isEqual:@"matrix"], report = [self.mode isEqual:@"modelReport"];
    NSString *active = SSString(self.models.firstObject, @"documentID");
    if (trace || matrix) {
        NSError *error = nil;
        NSDictionary *catalog = SSRun(@{@"command":@"analysisObjects", @"models":self.models}, &error);
        if (!catalog) { SSShowError(parent, error); return; }
        NSMutableArray *kinds = [NSMutableArray arrayWithObject:@[@"", @"全部链接"]];
        for (NSString *kind in SSArray(catalog, @"kinds")) [kinds addObject:@[kind, kind]];
        self.kind = Choices(kinds, @"");
        if (trace) {
            self.object = AnalysisObjects(SSArray(catalog, @"nodes"), active, selected);
            if (!self.object.numberOfItems) { SSShowError(parent, SSError(@"添加模型对象后即可分析依赖。")); return; }
            self.direction = Choices(@[@[@"downstream", @"下游影响"], @[@"upstream", @"上游血缘"], @[@"both", @"上游及下游"]], @"downstream");
            self.depth = Choices(@[@[@"0", @"全部层级"], @[@"1", @"1 层"], @[@"2", @"2 层"], @[@"3", @"3 层"], @[@"5", @"5 层"], @[@"10", @"10 层"]], @"0");
            [form addObjectsFromArray:@[FormRow(@"起始对象", self.object), FormRow(@"分析方向", self.direction), FormRow(@"追踪深度", self.depth)]];
            self.ruleName = SSLabelField(@"内置依赖关系", 12, NSFontWeightRegular, NSColor.secondaryLabelColor);
            self.ruleName.lineBreakMode = NSLineBreakByTruncatingTail;
            self.ruleAction = Choices(@[@[@"", @"默认操作"]], @"");
            self.ruleAction.enabled = NO;
            self.clearRules = SSButton(@"清除", nil, self, @selector(clearAnalysisRules:));
            self.clearRules.enabled = NO;
            [form addObject:FormRow(@"规则集", SSStack(@[
                SSButton(@"打开 RUL…", @"folder", self, @selector(openAnalysisRules:)), self.ruleName, self.clearRules
            ], NSUserInterfaceLayoutOrientationHorizontal, 8))];
            [form addObject:FormRow(@"规则操作", self.ruleAction)];
        } else {
            NSArray *choices = ModelChoices(self.models);
            self.from = Choices(choices, active);
            self.to = Choices(choices, active);
            [form addObjectsFromArray:@[FormRow(@"源模型", self.from), FormRow(@"目标模型", self.to)]];
        }
        [form addObject:FormRow(@"链接类型", self.kind)];
    } else {
        self.multi = [NSButton checkboxWithTitle:@"包括其他已打开的模型" target:nil action:nil];
        self.multi.enabled = self.models.count > 1;
        [form addObject:self.multi];
        self.scope = Choices(@[@[@"details", @"对象及字段"], @[@"objects", @"主要对象"]], @"details");
        [form addObject:FormRow(@"对象范围", self.scope)];
        if (report) {
            self.properties = ReportChecks(@[@[@"summary", @"模型概览"], @[@"objects", @"对象列表"],
                @[@"dependencies", @"依赖关系"], @[@"diagrams", @"嵌入模型图"], @[@"charts", @"对象数量图"]], YES);
            self.properties.lastObject.state = NSControlStateValueOff;
            self.section = Choices(@[], @"");
            self.section.target = self;
            self.section.action = @selector(selectSection:);
            [form addObject:FormRow(@"报告章节", SSStack(self.properties, NSUserInterfaceLayoutOrientationHorizontal, 10))];
        } else {
            NSArray *headers = @[@"模型", @"类型", @"对象", @"标识", @"数据类型", @"备注"];
            NSMutableArray *defs = [NSMutableArray array];
            for (NSString *name in headers) [defs addObject:@[name, name]];
            self.properties = ReportChecks(defs, YES);
            [form addObject:FormRow(@"显示列", SSStack(self.properties, NSUserInterfaceLayoutOrientationHorizontal, 8))];
        }
    }
    if (!trace) {
        self.filter = [[NSSearchField alloc] init];
        self.filter.placeholderString = matrix ? @"按源或目标名称筛选" : @"按名称、类型或属性筛选";
        [form addObject:FormRow(@"筛选", self.filter)];
    }
    if (self.properties) {
        [form addObject:FormRow(@"模板", SSStack(@[
            SSButton(@"打开模板…", @"folder", self, @selector(openTemplate:)),
            SSButton(@"保存模板…", @"square.and.arrow.down", self, @selector(saveTemplate:))
        ], NSUserInterfaceLayoutOrientationHorizontal, 8))];
    }
    self.grid = EditorTable(self, @[], self.title);
    self.grid.columnAutoresizingStyle = NSTableViewNoColumnAutoresizing;
    NSScrollView *scroll = SSScroll(self.grid, YES);
    [scroll.heightAnchor constraintEqualToConstant:240].active = YES;
    self.status = SSLabelField(@"", 12, NSFontWeightRegular, NSColor.secondaryLabelColor);
    NSButton *preview = SSButton(@"更新预览", @"arrow.clockwise", self, @selector(preview:));
    NSMutableArray *bar = [NSMutableArray arrayWithObjects:preview, self.status, FlexibleSpacer(), nil];
    if (trace) [bar addObject:SSButton(@"生成分析图", @"point.3.connected.trianglepath.dotted", self, @selector(generateImpactModel:))];
    if (self.section) [bar insertObject:self.section atIndex:1];
    NSArray *formats = @[@[@"html", @"HTML"], @[@"rtf", @"RTF"]];
    if (!report) formats = [@[@[@"csv", @"CSV"], @[@"xlsx", @"Excel 工作簿"]] arrayByAddingObjectsFromArray:[formats arrayByAddingObject:@[@"xml", @"XML"]]];
    self.format = Choices(formats, report ? @"html" : @"csv");
    [self.format setAccessibilityLabel:@"报告格式"];
    [bar addObject:self.format];
    [bar addObject:SSButton(@"导出…", @"square.and.arrow.up", self, @selector(exportResult:))];
    [form addObjectsFromArray:@[SSStack(bar, NSUserInterfaceLayoutOrientationHorizontal, 9), scroll]];
    [self show:parent title:self.title content:Form(form) width:760];
    [self preview:nil];
}

- (NSDictionary *)analysisRequest {
    NSMutableDictionary *request = [@{@"command":self.mode, @"title":self.title} mutableCopy];
    request[@"models"] = self.multi && self.multi.state == NSControlStateValueOff ? @[self.models.firstObject] : self.models;
    NSMutableDictionary *options = [@{@"filter":self.filter.stringValue ?: @"", @"scope":Choice(self.scope)} mutableCopy];
    if (self.object) {
        request[@"location"] = self.object.selectedItem.representedObject;
        request[@"direction"] = Choice(self.direction);
        request[@"kinds"] = Choice(self.kind).length ? @[Choice(self.kind)] : @[];
        request[@"depth"] = @([Choice(self.depth) integerValue]);
        if (self.rulePath.length) {
            request[@"rulePath"] = self.rulePath;
            request[@"ruleAction"] = Choice(self.ruleAction);
        }
    } else if (self.from) {
        request[@"from"] = Choice(self.from);
        request[@"to"] = Choice(self.to);
        request[@"value"] = Choice(self.kind);
    } else if (self.section) {
        options[@"sections"] = [self chosenProperties];
    } else {
        options[@"columns"] = [self chosenProperties];
    }
    request[@"report"] = options;
    return request;
}

- (NSArray *)chosenProperties {
    NSArray *checked = CheckedValues(self.properties);
    NSMutableArray *ordered = [NSMutableArray array];
    for (NSString *name in self.propertyOrder) if ([checked containsObject:name]) [ordered addObject:name];
    for (NSString *name in checked) if (![ordered containsObject:name]) [ordered addObject:name];
    return ordered;
}

- (NSDictionary *)refresh {
    if (self.properties && !CheckedValues(self.properties).count) {
        self.message.stringValue = self.section ? @"请至少选择一个章节。" : @"请至少选择一列。";
        self.message.hidden = NO;
        return nil;
    }
    NSError *error = nil;
    NSDictionary *request = [self analysisRequest];
    NSDictionary *result = SSRun(request, &error);
    if (!result) {
        self.message.stringValue = error.localizedDescription;
        self.message.hidden = NO;
        self.resultTable = @{};
        self.sections = @[];
        [self.section removeAllItems];
        [self showTable:self.resultTable];
        return nil;
    }
    self.message.hidden = YES;
    if (self.section) {
        NSInteger old = self.section.indexOfSelectedItem;
        self.sections = SSArray(result, @"sections");
        [self.section removeAllItems];
        for (NSDictionary *section in self.sections) [self.section addItemWithTitle:SSString(section, @"title")];
        if (old >= 0 && old < self.section.numberOfItems) [self.section selectItemAtIndex:old];
        [self selectSection:nil];
    } else {
        [self showTable:result[@"table"]];
    }
    return request;
}
- (void)showTable:(NSDictionary *)data {
    self.resultTable = data;
    for (NSTableColumn *column in self.grid.tableColumns.copy) [self.grid removeTableColumn:column];
    NSArray *headers = SSArray(data, @"headers");
    for (NSUInteger i = 0; i < headers.count; i++) {
        NSTableColumn *column = [[NSTableColumn alloc] initWithIdentifier:[@(i) stringValue]];
        column.title = headers[i];
        column.width = i == 0 ? 164 : 141;
        column.minWidth = 64;
        [self.grid addTableColumn:column];
    }
    [self.grid reloadData];
    self.status.stringValue = [NSString stringWithFormat:@"%lu 行", (unsigned long)SSArray(data, @"rows").count];
}
- (void)preview:(id)sender { [self refresh]; }
- (BOOL)applyAnalysisRulesAtURL:(NSURL *)url error:(NSError **)error {
    NSDictionary *result = SSRun(@{@"command":@"openAnalysisRules", @"path":url.path}, error);
    if (!result) return NO;
    NSArray *actions = SSArray(result, @"ruleActions");
    if (!actions.count) {
        if (error) *error = SSError(@"此规则集没有启用的分析操作。");
        return NO;
    }
    self.rulePath = url.path;
    self.ruleName.stringValue = SSString(result, @"ruleName").length ? SSString(result, @"ruleName") : url.lastPathComponent;
    self.ruleName.toolTip = url.path;
    [self.ruleAction removeAllItems];
    NSDictionary *labels = @{@"Change":@"更改", @"Delete":@"删除", @"Lineage":@"血缘"};
    for (NSString *action in actions) {
        [self.ruleAction addItemWithTitle:labels[action] ?: action];
        self.ruleAction.lastItem.representedObject = action;
    }
    NSInteger defaultAction = [self.ruleAction indexOfItemWithRepresentedObject:@"Change"];
    [self.ruleAction selectItemAtIndex:MAX(0, defaultAction)];
    self.ruleAction.enabled = actions.count > 1;
    BOOL upstream = [SSString(result, @"ruleFamily") isEqual:@"Lineage"];
    [self.direction selectItemAtIndex:[self.direction indexOfItemWithRepresentedObject:upstream ? @"upstream" : @"downstream"]];
    self.direction.enabled = NO;
    [self.kind selectItemAtIndex:0];
    self.kind.enabled = NO;
    self.clearRules.enabled = YES;
    [self preview:nil];
    return YES;
}
- (void)openAnalysisRules:(id)sender {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:@"rul"] ?: UTTypeData];
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSError *error = nil;
        if (![self applyAnalysisRulesAtURL:panel.URL error:&error]) {
            self.message.stringValue = error.localizedDescription;
            self.message.hidden = NO;
        }
    }];
}
- (void)clearAnalysisRules:(id)sender {
    self.rulePath = nil;
    self.ruleName.stringValue = @"内置依赖关系";
    self.ruleName.toolTip = nil;
    [self.ruleAction removeAllItems];
    [self.ruleAction addItemWithTitle:@"默认操作"];
    self.ruleAction.enabled = NO;
    self.direction.enabled = YES;
    self.kind.enabled = YES;
    self.clearRules.enabled = NO;
    [self preview:nil];
}
- (BOOL)applyTemplateAtURL:(NSURL *)url error:(NSError **)error {
    NSDictionary *result = SSRun(@{@"command":@"openReportTemplate", @"path":url.path}, error);
    if (!result) return NO;
    NSDictionary *reportTemplate = result[@"reportTemplate"];
    if (![SSString(reportTemplate, @"mode") isEqual:self.mode]) {
        if (error) *error = SSError(@"请在对应的模型报告或列表报告中打开此模板。");
        return NO;
    }
    NSDictionary *options = reportTemplate[@"options"];
    [self.scope selectItemAtIndex:[self.scope indexOfItemWithRepresentedObject:options[@"scope"]]];
    [self.format selectItemAtIndex:[self.format indexOfItemWithRepresentedObject:options[@"format"]]];
    self.filter.stringValue = SSString(options, @"filter");
    NSArray *selected = SSArray(options, self.section ? @"sections" : @"columns");
    self.propertyOrder = selected;
    for (NSButton *check in self.properties) check.state = [selected containsObject:check.identifier] ?
        NSControlStateValueOn : NSControlStateValueOff;
    [self preview:nil];
    return YES;
}
- (NSData *)templateData:(NSError **)error {
    NSMutableDictionary *options = [[self analysisRequest][@"report"] mutableCopy];
    options[@"format"] = Choice(self.format);
    NSDictionary *result = SSRun(@{@"command":@"saveReportTemplate", @"value":self.mode, @"report":options}, error);
    return result ? [[NSData alloc] initWithBase64EncodedString:SSString(result, @"data") options:0] : nil;
}
- (void)openTemplate:(id)sender {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:@"sreport"] ?: UTTypeJSON];
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSError *error = nil;
        if (![self applyTemplateAtURL:panel.URL error:&error]) SSShowError(self.window, error);
    }];
}
- (void)saveTemplate:(id)sender {
    NSError *error = nil;
    NSData *data = [self templateData:&error];
    if (!data) { SSShowError(self.window, error); return; }
    [self saveData:data extension:@"sreport"];
}
- (void)generateImpactModel:(id)sender {
    NSMutableDictionary *request = [[self analysisRequest] mutableCopy];
    request[@"command"] = @"impactModel";
    [request removeObjectForKey:@"title"];
    NSError *error = nil;
    NSDictionary *result = SSRun(request, &error);
    if (result) [(id<SSModelPresenter>)NSApp.delegate presentModel:result[@"model"]];
    else SSShowError(self.window, error);
}
- (void)selectSection:(id)sender {
    NSInteger index = self.section.indexOfSelectedItem;
    if (index < 0 || index >= (NSInteger)self.sections.count) return;
    NSDictionary *section = self.sections[index];
    [self showTable:section[@"table"]];
    NSUInteger figureCount = SSArray(section, @"figures").count;
    if (figureCount) self.status.stringValue = [NSString stringWithFormat:@"%lu 张图", (unsigned long)figureCount];
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table { return SSArray(self.resultTable, @"rows").count; }
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSArray *values = SSArray(self.resultTable, @"rows")[row];
    NSUInteger i = column.identifier.integerValue;
    if (i >= values.count) return nil;
    NSTextField *label = SSLabelField(values[i], 12, NSFontWeightRegular, NSColor.labelColor);
    label.selectable = YES;
    label.toolTip = values[i];
    return label;
}
- (NSData *)exportDataForRequest:(NSDictionary *)request error:(NSError **)error {
    NSString *format = Choice(self.format);
    NSMutableDictionary *export = self.section ? [request mutableCopy] : [@{@"command":@"exportReport", @"title":self.title, @"table":self.resultTable} mutableCopy];
    NSMutableDictionary *options = [export[@"report"] mutableCopy] ?: [NSMutableDictionary dictionary];
    options[@"format"] = format;
    export[@"report"] = options;
    if (self.section && [format isEqual:@"rtf"] && [SSArray(options, @"sections") containsObject:@"diagrams"]) {
        NSMutableDictionary *canvasRequest = [request mutableCopy];
        canvasRequest[@"reportCanvases"] = @YES;
        NSDictionary *canvases = SSRun(canvasRequest, error);
        if (!canvases) return nil;
        NSMutableArray *images = [NSMutableArray array];
        NSUInteger size = 0;
        for (NSDictionary *canvas in SSArray(canvases, @"reportCanvases")) {
            @autoreleasepool {
                SSDiagram *diagram = [[SSDiagram alloc] initWithFrame:NSZeroRect];
                diagram.model = canvas;
                NSData *image = [diagram imageForReport:error];
                if (!image) return nil;
                size += image.length;
                if (size > 16*1024*1024) {
                    if (error) *error = SSError(@"报告图形超过 16 MB。");
                    return nil;
                }
                [images addObject:[image base64EncodedStringWithOptions:0]];
            }
        }
        export[@"reportImages"] = images;
    }
    NSDictionary *result = SSRun(export, error);
    if (!result) return nil;
    NSData *data = [format isEqual:@"xlsx"] ? [[NSData alloc] initWithBase64EncodedString:SSString(result, @"data") options:0] :
        [SSString(result, @"text") dataUsingEncoding:NSUTF8StringEncoding];
    if (!data && error) *error = SSError(@"报表无法编码。");
    return data;
}
- (void)exportResult:(id)sender {
    NSDictionary *request = [self refresh];
    if (!request) return;
    NSError *error = nil;
    NSData *data = [self exportDataForRequest:request error:&error];
    if (!data) { SSShowError(self.window, error); return; }
    [self saveData:data extension:Choice(self.format)];
}
- (void)saveData:(NSData *)data extension:(NSString *)format {
    NSSavePanel *panel = [NSSavePanel savePanel];
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:format] ?: UTTypeData];
    panel.nameFieldStringValue = [self.title stringByAppendingPathExtension:format];
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse choice) {
        if (choice != NSModalResponseOK) return;
        NSError *writeError = nil;
        if (![data writeToURL:panel.URL options:NSDataWritingAtomic error:&writeError]) SSShowError(self.window, writeError);
    }];
}
- (void)save:(id)sender { [self finish]; }
@end

void SSShowAnalysis(NSWindow *parent, NSArray<NSDictionary *> *models, NSString *mode, NSString *selected) {
    SSAnalysisSheet *sheet = [[SSAnalysisSheet alloc] init];
    sheet.models = models;
    sheet.mode = mode;
    [sheet present:parent selected:selected];
}

@interface SSTableReuseSheet : SSEditSheet <NSTableViewDelegate, NSTableViewDataSource>
@property SSDocument *document;
@property NSString *diagramID;
@property NSPopUpButton *source;
@property NSPopUpButton *package;
@property NSPopUpButton *mode;
@property NSTextField *code;
@property NSView *codeRow;
@property NSTableView *table;
@property NSArray *items;
@property NSButton *jump;
@property NSButton *sync;
@property NSButton *remove;
- (void)present:(NSWindow *)parent selected:(NSString *)selected;
@end

@implementation SSTableReuseSheet
- (NSArray<SSDocument *> *)sourceDocuments {
    NSMutableArray *documents = [NSMutableArray arrayWithObject:self.document];
    NSMutableSet *seen = [NSMutableSet setWithObject:SSString(self.document.model, @"documentID")];
    for (NSDocument *document in NSDocumentController.sharedDocumentController.documents) {
        if (![document isKindOfClass:SSDocument.class]) continue;
        SSDocument *other = (SSDocument *)document;
        NSString *identifier = SSString(other.model, @"documentID");
        if (!identifier.length || other.model[@"graph"] || [seen containsObject:identifier]) continue;
        [documents addObject:other];
        [seen addObject:identifier];
    }
    return documents;
}
- (void)present:(NSWindow *)parent selected:(NSString *)selected {
    self.source = Choices(@[], @"");
    self.source.target = self;
    self.source.action = @selector(changeSource:);
    self.package = PackageChoices(self.document.model, SSString(SSRow(SSArray(self.document.model, @"diagrams"), self.diagramID), @"packageID"), @"");
    self.mode = Choices(@[@[@"shortcut", @"快捷方式"], @[@"replica", @"同步副本"]], @"shortcut");
    self.mode.target = self;
    self.mode.action = @selector(changeMode:);
    self.code = Entry(nil, @"副本的物理表名");
    self.codeRow = FormRow(@"副本标识", self.code);
    self.table = EditorTable(self, @[@[@"name", @"名称", @160], @[@"code", @"标识", @120],
        @[@"kind", @"类型", @85], @[@"status", @"状态", @90], @[@"sourceName", @"源模型", @220]], @"表快捷方式与副本");
    NSScrollView *scroll = SSScroll(self.table, YES);
    [scroll.heightAnchor constraintEqualToConstant:195].active = YES;
    self.jump = SSButton(@"定位源表", @"arrow.up.right", self, @selector(jumpToSource:));
    self.sync = SSButton(@"同步所选副本", @"arrow.trianglehead.clockwise", self, @selector(syncReplica:));
    self.remove = SSButton(@"移除快捷方式", nil, self, @selector(removeShortcut:));
    [self show:parent title:@"表快捷方式与副本" content:Form(@[scroll,
        SSStack(@[SSButton(@"刷新", @"arrow.clockwise", self, @selector(refresh:)), self.jump, self.sync, self.remove],
            NSUserInterfaceLayoutOrientationHorizontal, 8),
        FormRow(@"复用方式", self.mode), FormRow(@"源表", self.source), FormRow(@"目标包", self.package), self.codeRow,
        SSStack(@[FlexibleSpacer(), SSButton(@"添加到当前图", @"plus", self, @selector(add:))],
            NSUserInterfaceLayoutOrientationHorizontal, 8)]) width:722];
    [self changeMode:nil];
    [self loadSources];
    [self loadItems:selected command:nil];
}
- (void)loadSources {
    NSDictionary *previous = self.source.selectedItem.representedObject;
    [self.source removeAllItems];
    for (SSDocument *document in self.sourceDocuments) {
        NSDictionary *model = document.model;
        for (NSDictionary *t in SSArray(model, @"tables")) {
            NSString *label = [NSString stringWithFormat:@"%@ · %@", SSString(model, @"name"), SSLabel(t)];
            NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:label action:nil keyEquivalent:@""];
            item.representedObject = @{@"documentID":model[@"documentID"], @"objectID":t[@"id"]};
            [self.source.menu addItem:item];
            if ([item.representedObject isEqual:previous]) [self.source selectItem:item];
        }
    }
    if (!self.source.selectedItem && self.source.numberOfItems) [self.source selectItemAtIndex:0];
    if (!self.code.stringValue.length) [self changeSource:nil];
}
- (void)changeMode:(id)sender { self.codeRow.hidden = ![Choice(self.mode) isEqual:@"replica"]; }
- (void)changeSource:(id)sender {
    NSDictionary *location = self.source.selectedItem.representedObject;
    for (SSDocument *document in self.sourceDocuments) {
        if (![document.model[@"documentID"] isEqual:location[@"documentID"]]) continue;
        NSDictionary *table = SSRow(SSArray(document.model, @"tables"), SSString(location, @"objectID"));
        self.code.stringValue = [SSString(table, @"code") stringByAppendingString:@"_copy"];
        break;
    }
}
- (NSDictionary *)selection {
    NSInteger row = self.table.selectedRow;
    return row >= 0 && row < (NSInteger)self.items.count ? self.items[row] : nil;
}
- (void)updateControls {
    NSDictionary *item = self.selection;
    self.jump.enabled = SSString(item[@"source"], @"objectID").length > 0;
    self.sync.enabled = self.jump.enabled && [item[@"kind"] isEqual:@"replica"];
    self.remove.enabled = [item[@"kind"] isEqual:@"shortcut"];
}
- (void)loadItems:(NSString *)selected command:(NSDictionary *)command {
    NSMutableArray *models = [NSMutableArray array];
    for (SSDocument *document in self.sourceDocuments) [models addObject:document.model];
    NSError *error = nil;
    NSDictionary *result = SSRun(@{@"command":@"tableReuse", @"models":models,
        @"tableReuse":command ?: @{}}, &error);
    self.message.hidden = result != nil;
    self.message.stringValue = error.localizedDescription ?: @"";
    if (!result) return;
    if (result[@"model"] && ![self.document.model isEqual:result[@"model"]]) {
        [self.document replaceModel:result[@"model"] actionName:[command[@"operation"] isEqual:@"sync"] ? @"同步表副本" : @"添加复用表"];
    }
    self.items = SSArray(result, @"tableReuse");
    [self.table reloadData];
    NSUInteger row = [self.items indexOfObjectPassingTest:^BOOL(NSDictionary *item, NSUInteger i, BOOL *stop) { return [item[@"id"] isEqual:selected]; }];
    if (row == NSNotFound && self.items.count) row = self.items.count - 1;
    if (row != NSNotFound) [self.table selectRowIndexes:[NSIndexSet indexSetWithIndex:row] byExtendingSelection:NO];
    [self updateControls];
}
- (void)refresh:(id)sender {
    [self loadSources];
    [self loadItems:SSString(self.selection, @"id") command:nil];
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table { return self.items.count; }
- (void)tableViewSelectionDidChange:(NSNotification *)note { [self updateControls]; }
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSDictionary *item = self.items[row];
    NSString *text = SSString(item, column.identifier);
    if ([column.identifier isEqual:@"kind"]) text = [text isEqual:@"shortcut"] ? @"快捷方式" : @"同步副本";
    if ([column.identifier isEqual:@"sourceName"] && !SSString(item[@"source"], @"objectID").length) {
        text = text.length ? [text stringByAppendingString:@"（源表未打开）"] : @"源表未打开";
    }
    NSTextField *label = SSLabelField(text, 12, NSFontWeightRegular, NSColor.labelColor);
    label.toolTip = text;
    return label;
}
- (void)add:(id)sender {
    [self.window makeFirstResponder:nil];
    NSDictionary *source = self.source.selectedItem.representedObject;
    if (!source) {
        self.message.stringValue = @"打开含有数据表的源模型后即可添加。";
        self.message.hidden = NO;
        return;
    }
    NSString *url = @"";
    for (SSDocument *document in self.sourceDocuments) {
        if ([document.model[@"documentID"] isEqual:source[@"documentID"]]) {
            NSURL *original = document.importURL;
            if ([original.pathExtension.lowercaseString isEqual:@"pdm"]) url = original.absoluteString ?: @"";
            break;
        }
    }
    [self loadItems:@"" command:@{@"operation":Choice(self.mode), @"source":source, @"sourceURL":url,
        @"packageID":Choice(self.package), @"diagramID":self.diagramID, @"code":Trim(self.code.stringValue)}];
}
- (void)syncReplica:(id)sender {
    NSString *identifier = SSString(self.selection, @"id");
    if (identifier.length) [self loadItems:identifier command:@{@"operation":@"sync", @"id":identifier}];
}
- (void)removeShortcut:(id)sender {
    NSString *identifier = SSString(self.selection, @"id");
    if (!identifier.length) return;
    NSError *error = nil;
    if (![self.document applyEdit:@{@"operation":@"deleteTableShortcut", @"id":identifier} name:@"移除表快捷方式" error:&error]) {
        self.message.stringValue = error.localizedDescription;
        self.message.hidden = NO;
        return;
    }
    [self refresh:nil];
}
- (void)jumpToSource:(id)sender {
    NSDictionary *location = self.selection[@"source"];
    for (SSDocument *document in self.sourceDocuments) {
        if (![document.model[@"documentID"] isEqual:location[@"documentID"]]) continue;
        NSString *identifier = SSString(location, @"objectID");
        [self finishThen:^{
            NSWindow *window = document.windowControllers.firstObject.window;
            [window makeKeyAndOrderFront:nil];
            [(SSWorkspace *)window.contentViewController selectTable:identifier reveal:YES];
        }];
        break;
    }
}
- (void)save:(id)sender { [self finish]; }
@end

void SSManageTableReuse(NSWindow *parent, SSDocument *document, NSString *diagramID, NSString *selected) {
    SSTableReuseSheet *sheet = [SSTableReuseSheet new];
    sheet.document = document;
    sheet.diagramID = diagramID;
    [sheet present:parent selected:selected];
}

@interface SSDesignSheet : SSEditSheet <NSTableViewDelegate, NSTableViewDataSource>
@property NSDictionary *model;
@property NSString *kind;
@property NSPopUpButton *source;
@property NSPopUpButton *target;
@property NSPopUpButton *join;
@property NSPopUpButton *discriminant;
@property NSTextField *code;
@property NSTextView *partitions;
@property NSTableView *fields;
@property NSMutableDictionary<NSString *, NSString *> *assignment;
@property NSArray<NSDictionary *> *columns;
- (void)present:(NSWindow *)parent selected:(NSString *)selected;
@end

@implementation SSDesignSheet
- (void)present:(NSWindow *)parent selected:(NSString *)selected {
    NSDictionary *titles = @{@"horizontal":@"水平拆分", @"vertical":@"垂直拆分", @"collapse":@"合并关联表", @"replicate":@"冗余字段"};
    BOOL split = [self.kind isEqual:@"horizontal"] || [self.kind isEqual:@"vertical"];
    BOOL collapse = [self.kind isEqual:@"collapse"];
    NSMutableArray *choices = [NSMutableArray array];
    for (NSDictionary *table in SSArray(self.model, @"tables")) {
        [choices addObject:@[table[@"id"], SSLabel(table)]];
    }
    self.source = Choices(choices, selected);
    self.source.target = self;
    self.source.action = @selector(updateSource:);
    NSMutableArray *rows = [NSMutableArray arrayWithObject:FormRow(@"源表", self.source)];
    if ([self.kind isEqual:@"horizontal"]) {
        self.discriminant = Choices(@[], @"");
        [rows addObject:FormRow(@"分区字段", self.discriminant)];
    }
    if (split) {
        self.partitions = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
        self.partitions.editable = YES;
        self.partitions.automaticQuoteSubstitutionEnabled = NO;
        NSScrollView *definitions = SSScroll(self.partitions, YES);
        [definitions.heightAnchor constraintEqualToConstant:70].active = YES;
        [self.partitions setAccessibilityLabel:@"分表标识"];
        [rows addObject:FormRow(@"分表标识", definitions)];
    } else {
        self.target = Choices(@[], @"");
        self.target.target = self;
        self.target.action = @selector(updateTarget:);
        [rows addObject:FormRow(collapse ? @"关联表" : @"目标表", self.target)];
        if (collapse) {
            self.join = Choices(@[], @"");
            self.code = Entry(nil, @"合并后表的标识");
            [rows addObject:FormRow(@"连接方式", self.join)];
            [rows addObject:FormRow(@"新表标识", self.code)];
        }
    }
    if ([self.kind isEqual:@"vertical"] || [self.kind isEqual:@"replicate"]) {
        NSArray *definitions = split ? @[@[@"code", @"非主键字段", @290], @[@"partition", @"分表标识", @250]] :
            @[@[@"code", @"源字段", @310], @[@"type", @"数据类型", @230]];
        self.fields = EditorTable(self, definitions, @"源字段");
        self.fields.allowsMultipleSelection = !split;
        NSScrollView *scroll = SSScroll(self.fields, YES);
        [scroll.heightAnchor constraintEqualToConstant:214].active = YES;
        [rows addObject:scroll];
    }
    NSString *help = @{
        @"horizontal":@"每行输入一个分表标识。选择整数分区字段后，每行填写「表名 | 下界 | 上界」。范围含下界，空白表示无界。已有数据可在「数据库 → SQLite 变更脚本」中复制到分表。",
        @"vertical":@"每行输入一个分表标识，然后为每个非主键字段填写分表标识。各分表通过主键连接。",
        @"collapse":@"通过外键或相同主键合成一张新表。新表保留源表的行粒度。",
        @"replicate":@"在下方选择要复制到目标表的字段，可使用 ⌘ 选择多行。"
    }[self.kind];
    [rows addObject:[NSTextField wrappingLabelWithString:help]];
    [self updateSource:nil];
    [self show:parent title:titles[self.kind] content:Form(rows) width:630];
}
- (void)updateSource:(id)sender {
    NSString *source = Choice(self.source);
    NSDictionary *table = SSRow(SSArray(self.model, @"tables"), source);
    [self.target removeAllItems];
    for (NSDictionary *other in SSArray(self.model, @"tables")) {
        if ([other[@"id"] isEqual:source]) continue;
        [self.target addItemWithTitle:SSLabel(other)];
        self.target.lastItem.representedObject = other[@"id"];
    }
    NSString *code = SSString(table, @"code");
    if (self.partitions) self.partitions.string = [NSString stringWithFormat:@"%@_1\n%@_2", code, code];
    if (self.code) self.code.stringValue = [code stringByAppendingString:@"_combined"];
    self.assignment = [NSMutableDictionary dictionary];
    NSArray *columns = SSArray(table, @"columns");
    if (self.discriminant) {
        [self.discriminant removeAllItems];
        [self.discriminant addItemWithTitle:@"仅创建分表结构"];
        self.discriminant.lastItem.representedObject = @"";
        for (NSDictionary *column in columns) {
            NSString *fieldCode = SSString(column, @"code");
            NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:fieldCode action:nil keyEquivalent:@""];
            item.representedObject = column[@"id"];
            [self.discriminant.menu addItem:item];
        }
    }
    if ([self.kind isEqual:@"vertical"]) {
        NSSet *keys = [NSSet setWithArray:SSArray(table, @"primaryKey")];
        columns = [columns filteredArrayUsingPredicate:[NSPredicate predicateWithBlock:^BOOL(NSDictionary *column, NSDictionary *bindings) {
            return ![keys containsObject:column[@"id"]];
        }]];
    }
    self.columns = columns;
    [self.fields reloadData];
    [self updateTarget:nil];
}
- (void)updateTarget:(id)sender {
    if (!self.join) return;
    [self.join removeAllItems];
    NSString *source = Choice(self.source), *target = Choice(self.target);
    for (NSDictionary *reference in SSArray(self.model, @"references")) {
        if (![reference[@"child"] isEqual:source] || ![reference[@"parent"] isEqual:target]) continue;
        [self.join addItemWithTitle:SSString(reference, @"code")];
        self.join.lastItem.representedObject = reference[@"id"];
    }
    [self.join addItemWithTitle:@"相同主键"];
    self.join.lastItem.representedObject = @"";
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table { return self.columns.count; }
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSDictionary *field = self.columns[row];
    if ([column.identifier isEqual:@"partition"]) {
        NSTextField *entry = Entry(self.assignment[field[@"id"]], @"填写分表标识");
        entry.identifier = field[@"id"];
        entry.target = self;
        entry.action = @selector(assignField:);
        entry.cell.sendsActionOnEndEditing = YES;
        return entry;
    }
    return SSLabelField(SSString(field, column.identifier), 12, NSFontWeightRegular, NSColor.labelColor);
}
- (void)assignField:(NSTextField *)entry {
    self.assignment[entry.identifier] = Trim(entry.stringValue);
}
- (void)save:(id)sender {
    if (![self.window makeFirstResponder:nil]) return;
    NSMutableDictionary *spec = [@{@"kind":self.kind, @"tableID":Choice(self.source)} mutableCopy];
    if (self.target) spec[@"targetID"] = Choice(self.target);
    if (self.join) spec[@"referenceID"] = Choice(self.join);
    if (self.code) spec[@"code"] = Trim(self.code.stringValue);
    NSString *discriminant = Choice(self.discriminant);
    if (discriminant.length) spec[@"discriminantID"] = discriminant;
    if (self.partitions) {
        NSMutableArray *partitions = [NSMutableArray array];
        NSMutableDictionary *assignments = [NSMutableDictionary dictionary];
        for (NSString *line in [self.partitions.string componentsSeparatedByCharactersInSet:NSCharacterSet.newlineCharacterSet]) {
            if (!Trim(line).length) continue;
            NSArray *values = discriminant.length ? [line componentsSeparatedByString:@"|"] : @[line];
            if (discriminant.length && values.count != 3) {
                self.message.stringValue = @"请按「表名 | 下界 | 上界」填写每个分表。";
                self.message.hidden = NO;
                return;
            }
            NSString *code = Trim(values[0]);
            if (!code.length) {
                self.message.stringValue = @"请输入分表标识。";
                self.message.hidden = NO;
                return;
            }
            NSMutableArray *fields = [NSMutableArray array];
            assignments[code] = fields;
            NSMutableDictionary *partition = [@{@"code":code, @"columnIDs":fields} mutableCopy];
            if (discriminant.length) {
                partition[@"lower"] = Trim(values[1]);
                partition[@"upper"] = Trim(values[2]);
            }
            [partitions addObject:partition];
        }
        for (NSDictionary *column in self.columns) {
            NSString *identifier = column[@"id"];
            NSString *partition = self.assignment[identifier] ?: @"";
            [assignments[partition] addObject:identifier];
        }
        spec[@"partitions"] = partitions;
    } else if (self.fields) {
        NSMutableArray *fields = [NSMutableArray array];
        [self.fields.selectedRowIndexes enumerateIndexesUsingBlock:^(NSUInteger index, BOOL *stop) {
            [fields addObject:self.columns[index][@"id"]];
        }];
        spec[@"columnIDs"] = fields;
    }
    NSString *error = self.commit(spec);
    if (error) {
        self.message.stringValue = error;
        self.message.hidden = NO;
        return;
    }
    [self finish];
}
@end

void SSDesignTables(NSWindow *parent, NSDictionary *model, NSString *kind, NSString *selected, SSCommit commit) {
    SSDesignSheet *sheet = [[SSDesignSheet alloc] init];
    sheet.model = model;
    sheet.kind = kind;
    sheet.commit = commit;
    [sheet present:parent selected:selected];
}

@interface SSWarehouseSheet : SSEditSheet <NSTableViewDelegate, NSTableViewDataSource>
@property NSDictionary *model;
@property NSPopUpButton *source;
@property NSPopUpButton *package;
@property NSPopUpButton *aggregation;
@property NSPopUpButton *dimensionFact;
@property NSTextField *name;
@property NSTableView *measures;
@property NSTableView *dimensions;
@property NSTableView *additionalFacts;
@property NSArray<NSDictionary *> *fields;
@property NSArray<NSDictionary *> *parents;
@property NSArray<NSDictionary *> *factCandidates;
@property NSMutableDictionary<NSString *, NSSet<NSString *> *> *dimensionSelections;
@property NSString *displayedDimensionFactID;
- (void)present:(NSWindow *)window selected:(NSString *)selected;
@end

@implementation SSWarehouseSheet
- (void)present:(NSWindow *)window selected:(NSString *)selected {
    NSMutableArray *choices = [NSMutableArray array];
    for (NSString *collection in @[@"tables", @"views"]) {
        for (NSDictionary *object in SSArray(self.model, collection)) {
            if (!SSArray(object, @"columns").count) continue;
            [choices addObject:@[object[@"id"], SSLabel(object)]];
        }
    }
    self.source = Choices(choices, selected);
    self.source.target = self;
    self.source.action = @selector(pickSource:);
    self.name = Entry(nil, @"多维图名称");
    self.package = PackageChoices(self.model, @"", @"");
    self.aggregation = Choices(@[@[@"SUM", @"求和"], @[@"AVG", @"平均"], @[@"MIN", @"最小值"],
        @[@"MAX", @"最大值"], @[@"COUNT", @"计数"]], @"SUM");
    self.measures = EditorTable(self, @[@[@"name", @"度量字段", @164], @[@"type", @"数据类型", @140]], @"度量字段");
    self.dimensions = EditorTable(self, @[@[@"name", @"维度表", @160], @[@"code", @"关联外键", @144]], @"维度表");
    self.additionalFacts = EditorTable(self, @[@[@"name", @"事实来源", @230], @[@"code", @"标识", @180]], @"附加事实来源");
    self.additionalFacts.allowsMultipleSelection = YES;
    self.dimensionSelections = [NSMutableDictionary dictionary];
    NSMutableArray *grids = [NSMutableArray array];
    for (NSTableView *grid in @[self.measures, self.dimensions]) {
        grid.allowsMultipleSelection = YES;
        grid.allowsEmptySelection = YES;
        NSScrollView *scroll = SSScroll(grid, YES);
        [scroll.heightAnchor constraintEqualToConstant:215].active = YES;
        [grids addObject:scroll];
    }
    NSStackView *pickers = SSStack(grids, NSUserInterfaceLayoutOrientationHorizontal, 10);
    pickers.distribution = NSStackViewDistributionFillEqually;
    NSScrollView *additionalFacts = SSScroll(self.additionalFacts, YES);
    [additionalFacts.heightAnchor constraintEqualToConstant:125].active = YES;
    [self pickSource:nil];
    NSArray *controls = @[
        FormRow(@"事实来源", self.source), FormRow(@"图名称", self.name), FormRow(@"所属包", self.package),
        FormRow(@"选中度量的聚合函数", self.aggregation),
        [NSTextField wrappingLabelWithString:@"用 ⌘ 选择度量字段和维度外键。可添加多个事实来源，每个来源会生成独立事实、Cube 和提取查询。附加事实自动选择数值字段和全部维度，可在下方逐个配置。聚合函数默认为求和，维度沿可达外键路径包含上级表。"],
        FormRow(@"维度配置事实来源", self.dimensionFact),
        pickers, FormRow(@"附加事实来源", additionalFacts),
    ];
    [self show:window title:@"从物理模型生成多维图" content:Form(controls) width:710];
}
- (void)pickSource:(id)sender {
    NSString *identifier = Choice(self.source);
    NSDictionary *source = SSRow(SSArray(self.model, @"tables"), identifier) ?: SSRow(SSArray(self.model, @"views"), identifier);
    self.name.stringValue = source ? [SSString(source, @"name") stringByAppendingString:@" 多维图"] : @"";
    NSDictionary *result = SSRun(@{@"command":@"warehouseCandidates", @"model":self.model, @"id":identifier}, nil);
    NSSet *suggested = [NSSet setWithArray:SSArray(result, @"measureIDs")];
    NSMutableArray *fields = [NSMutableArray array];
    NSMutableIndexSet *selected = [NSMutableIndexSet indexSet];
    for (NSDictionary *column in SSArray(source, @"columns")) {
        if ([suggested containsObject:column[@"id"]]) [selected addIndex:fields.count];
        NSString *type = SSString(column, @"type");
        if (!type.length) type = SSString(SSRow(SSArray(self.model, @"domains"), column[@"domainID"]), @"type");
        [fields addObject:@{@"id":column[@"id"], @"name":SSString(column, @"code"), @"type":type}];
    }
    self.fields = fields;
    NSMutableArray *factCandidates = [NSMutableArray array];
    for (NSString *collection in @[@"tables", @"views"]) {
        for (NSDictionary *candidate in SSArray(self.model, collection)) {
            if ([candidate[@"id"] isEqual:identifier] || !SSArray(candidate, @"columns").count) continue;
            [factCandidates addObject:@{@"id":candidate[@"id"], @"name":SSString(candidate, @"name"), @"code":SSString(candidate, @"code")}];
        }
    }
    self.factCandidates = factCandidates;
    self.dimensionSelections = [NSMutableDictionary dictionary];
    NSMutableArray *dimensionFactChoices = [NSMutableArray arrayWithObject:@[
        identifier, [NSString stringWithFormat:@"当前事实 · %@", SSLabel(source)]]];
    for (NSDictionary *candidate in factCandidates) {
        [dimensionFactChoices addObject:@[candidate[@"id"], [NSString stringWithFormat:@"%@ · %@", candidate[@"name"], candidate[@"code"]]]];
    }
    for (NSDictionary *reference in SSArray(self.model, @"references")) {
        NSString *factID = SSString(reference, @"child");
        if (!factID.length || [SSString(reference, @"parent") isEqual:factID]) continue;
        NSMutableSet *selectedReferences = [self.dimensionSelections[factID] mutableCopy] ?: [NSMutableSet set];
        [selectedReferences addObject:SSString(reference, @"id")];
        self.dimensionSelections[factID] = selectedReferences;
    }
    self.dimensionFact = Choices(dimensionFactChoices, identifier);
    self.dimensionFact.target = self;
    self.dimensionFact.action = @selector(pickDimensionFact:);
    [self.measures reloadData];
    [self.additionalFacts reloadData];
    [self.measures selectRowIndexes:selected byExtendingSelection:NO];
    [self.additionalFacts deselectAll:nil];
    [self loadDimensionChoicesForFactID:identifier];
}
- (void)saveCurrentDimensionSelection {
    NSString *factID = self.displayedDimensionFactID;
    if (!factID.length) return;
    NSMutableSet *selectedReferences = [NSMutableSet set];
    [self.dimensions.selectedRowIndexes enumerateIndexesUsingBlock:^(NSUInteger index, BOOL *stop) {
        if (index < self.parents.count) [selectedReferences addObject:self.parents[index][@"id"]];
    }];
    self.dimensionSelections[factID] = selectedReferences;
}
- (void)loadDimensionChoicesForFactID:(NSString *)factID {
    self.displayedDimensionFactID = factID;
    NSDictionary *result = SSRun(@{@"command":@"warehouseCandidates", @"model":self.model, @"id":factID}, nil);
    NSMutableArray *parents = [NSMutableArray array];
    for (NSDictionary *reference in SSArray(result, @"dimensions")) {
        NSDictionary *table = SSRow(SSArray(self.model, @"tables"), reference[@"parent"]);
        [parents addObject:@{@"id":reference[@"id"], @"name":SSLabel(table), @"code":SSString(reference, @"code")}];
    }
    self.parents = parents;
    [self.dimensions reloadData];
    NSSet *selectedReferences = self.dimensionSelections[factID] ?: [NSSet set];
    NSMutableIndexSet *selectedRows = [NSMutableIndexSet indexSet];
    [parents enumerateObjectsUsingBlock:^(NSDictionary *reference, NSUInteger index, BOOL *stop) {
        if ([selectedReferences containsObject:reference[@"id"]]) [selectedRows addIndex:index];
    }];
    [self.dimensions selectRowIndexes:selectedRows byExtendingSelection:NO];
}
- (void)pickDimensionFact:(id)sender {
    [self saveCurrentDimensionSelection];
    [self loadDimensionChoicesForFactID:Choice(self.dimensionFact)];
}
- (NSArray<NSString *> *)referenceIDsForFactID:(NSString *)factID {
    NSSet *selectedReferences = self.dimensionSelections[factID];
    NSMutableArray *referenceIDs = [NSMutableArray array];
    for (NSDictionary *reference in SSArray(self.model, @"references")) {
        if (![reference[@"child"] isEqual:factID] || [reference[@"parent"] isEqual:factID]) continue;
        if (!selectedReferences || [selectedReferences containsObject:reference[@"id"]])
            [referenceIDs addObject:reference[@"id"]];
    }
    return referenceIDs;
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table {
    if (table == self.measures) return self.fields.count;
    if (table == self.dimensions) return self.parents.count;
    return self.factCandidates.count;
}
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSArray *items = table == self.measures ? self.fields : (table == self.dimensions ? self.parents : self.factCandidates);
    NSDictionary *item = items[row];
    return SSLabelField(SSString(item, column.identifier), 12, NSFontWeightRegular, NSColor.labelColor);
}
- (void)save:(id)sender {
    if (![self.window makeFirstResponder:nil]) return;
    [self saveCurrentDimensionSelection];
    NSMutableArray *measures = [NSMutableArray array], *references = [NSMutableArray array];
    [self.measures.selectedRowIndexes enumerateIndexesUsingBlock:^(NSUInteger index, BOOL *stop) {
        [measures addObject:self.fields[index][@"id"]];
    }];
    NSMutableDictionary *aggregations = [NSMutableDictionary dictionary];
    for (NSString *measure in measures) aggregations[measure] = Choice(self.aggregation);
    NSString *sourceID = Choice(self.source);
    [references addObjectsFromArray:[self referenceIDsForFactID:sourceID]];
    NSMutableArray *facts = [NSMutableArray arrayWithObject:@{@"sourceID":sourceID, @"measureIDs":measures,
        @"referenceIDs":references, @"aggregations":aggregations}];
    [self.additionalFacts.selectedRowIndexes enumerateIndexesUsingBlock:^(NSUInteger index, BOOL *stop) {
        NSString *factID = self.factCandidates[index][@"id"];
        NSArray *referenceIDs = [self referenceIDsForFactID:factID];
        [facts addObject:@{@"sourceID":factID, @"referenceIDs":referenceIDs}];
    }];
    NSString *error = self.commit(@{@"name":Trim(self.name.stringValue), @"sourceID":sourceID, @"packageID":Choice(self.package),
        @"measureIDs":measures, @"referenceIDs":references, @"facts":facts});
    if (error) {
        self.message.stringValue = error;
        self.message.hidden = NO;
    } else [self finish];
}
@end

void SSGenerateWarehouse(NSWindow *window, NSDictionary *model, NSString *selected, SSCommit commit) {
    SSWarehouseSheet *sheet = [[SSWarehouseSheet alloc] init];
    sheet.model = model;
    sheet.commit = commit;
    [sheet present:window selected:selected];
}

@interface SSCubeDataSheet : SSEditSheet <NSTableViewDataSource, NSTableViewDelegate>
@property NSDictionary *model;
@property NSArray<NSDictionary *> *queries;
@property NSTableView *queryList;
@property NSTextField *address;
@property NSTextField *username;
@property NSSecureTextField *password;
@property NSTextField *scope;
@property NSTextField *java;
@property NSTextField *drivers;
@property NSPopUpButton *extension;
@property NSPopUpButton *encoding;
@property NSPopUpButton *characterCase;
@property NSTextField *separator;
@property NSTextField *delimiter;
@property NSButton *header;
@property NSButton *noAccent;
@property BOOL busy;
- (void)present:(NSWindow *)parent diagramID:(NSString *)diagramID;
- (void)exportToDirectory:(NSURL *)directory;
@end

@implementation SSCubeDataSheet
- (void)pickJava:(id)sender {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.canChooseFiles = YES;
    panel.canChooseDirectories = NO;
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response == NSModalResponseOK) self.java.stringValue = panel.URL.path;
    }];
}
- (void)pickDrivers:(id)sender {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:@"jar"] ?: UTTypeData];
    panel.allowsMultipleSelection = YES;
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response == NSModalResponseOK) self.drivers.stringValue = [[panel.URLs valueForKey:@"path"] componentsJoinedByString:@":"];
    }];
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table { return self.queries.count; }
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSDictionary *query = self.queries[row];
    NSString *value = [column.identifier isEqual:@"sql"] ? SSString(query, @"sql") : SSString(query, @"name");
    NSTextField *label = SSLabelField(value, 12, NSFontWeightRegular, NSColor.labelColor);
    label.toolTip = value;
    return label;
}
- (void)save:(id)sender {
    if (self.busy) return;
    [self.window makeFirstResponder:nil];
    if (!Trim(self.address.stringValue).length || self.queryList.selectedRowIndexes.count == 0) {
        self.message.stringValue = @"请输入 JDBC 地址并选择至少一个 Cube 查询。";
        self.message.hidden = NO;
        return;
    }
    NSOpenPanel *folder = [NSOpenPanel openPanel];
    folder.canChooseDirectories = YES;
    folder.canChooseFiles = NO;
    folder.canCreateDirectories = YES;
    folder.prompt = @"选择文件夹";
    [folder beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response == NSModalResponseOK) [self exportToDirectory:folder.URL];
    }];
}
- (void)exportToDirectory:(NSURL *)directory {
    if (self.busy) return;
    NSMutableArray *selected = [NSMutableArray array];
    [self.queryList.selectedRowIndexes enumerateIndexesUsingBlock:^(NSUInteger index, BOOL *stop) {
        if (index < self.queries.count) [selected addObject:self.queries[index]];
    }];
    NSMutableArray *jars = [NSMutableArray array];
    for (NSString *jar in [self.drivers.stringValue componentsSeparatedByString:@":"]) {
        if (Trim(jar).length) [jars addObject:Trim(jar)];
    }
    NSDictionary *connection = @{@"url":Trim(self.address.stringValue), @"user":self.username.stringValue,
        @"password":self.password.stringValue, @"scope":Trim(self.scope.stringValue),
        @"java":Trim(self.java.stringValue), @"jars":jars};
    NSString *separator = self.separator.stringValue;
    if ([separator isEqual:@"\\t"]) separator = @"\t";
    NSDictionary *options = @{@"header":self.header.state == NSControlStateValueOn ? @YES : @NO,
        @"separator":separator, @"delimiter":self.delimiter.stringValue,
        @"encoding":Choice(self.encoding), @"characterCase":Choice(self.characterCase),
        @"noAccent":self.noAccent.state == NSControlStateValueOn ? @YES : @NO};
    NSString *extension = Choice(self.extension);
    self.busy = YES;
    self.saveButton.enabled = NO;
    self.message.hidden = NO;
    self.message.textColor = NSColor.secondaryLabelColor;
    self.message.stringValue = @"正在连接并导出 Cube 数据…";
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        NSString *failure = nil;
        NSUInteger written = 0;
        for (NSDictionary *query in selected) {
            NSError *error = nil;
            NSDictionary *result = SSRun(@{@"command":@"exportCubeFile", @"jdbc":connection,
                @"path":directory.path, @"value":SSString(query, @"sql"), @"warehouseData":options,
                @"cubeFileName":SSString(query, @"fileName"), @"cubeExtension":extension}, &error);
            if (SSArray(result, @"paths").count != 1) {
                failure = error.localizedDescription ?: @"无法写入 Cube 数据文件。";
                break;
            }
            written++;
        }
        dispatch_async(dispatch_get_main_queue(), ^{
            self.busy = NO;
            self.saveButton.enabled = YES;
            self.message.textColor = failure ? NSColor.systemRedColor : NSColor.secondaryLabelColor;
            self.message.stringValue = failure ? [NSString stringWithFormat:@"已写入 %lu 个数据文件。%@", (unsigned long)written, failure] :
                [NSString stringWithFormat:@"已写入 %lu 个数据文件。", (unsigned long)written];
            self.message.hidden = NO;
        });
    });
}
- (void)present:(NSWindow *)parent diagramID:(NSString *)diagramID {
    NSError *error = nil;
    NSDictionary *response = SSRun(@{@"command":@"warehouseCubeQueries", @"model":self.model, @"id":diagramID}, &error);
    if (!response) {
        SSShowError(parent, error);
        return;
    }
    self.queries = SSArray(response, @"cubeQueries");
    self.queryList = EditorTable(self, @[@[@"name", @"多维数据集", @190], @[@"sql", @"提取查询", @440]], @"Cube 提取查询");
    self.queryList.allowsMultipleSelection = YES;
    NSScrollView *list = SSScroll(self.queryList, YES);
    [list.heightAnchor constraintEqualToConstant:150].active = YES;
    if (self.queries.count) [self.queryList selectRowIndexes:[NSIndexSet indexSetWithIndexesInRange:NSMakeRange(0, self.queries.count)] byExtendingSelection:NO];
    self.address = Entry(@"", @"jdbc:mysql://localhost:3306/database");
    self.username = Entry(@"", @"用户名");
    self.password = [[NSSecureTextField alloc] init];
    self.password.placeholderString = @"密码";
    self.scope = Entry(@"", @"可留空，使用连接默认库或 Schema");
    self.java = Entry(@"", @"系统 Java（JDK 17 或更新）");
    self.drivers = Entry(@"", @"JDBC 驱动及依赖 JAR");
    [self.username setAccessibilityLabel:@"用户名"];
    [self.password setAccessibilityLabel:@"密码"];
    [self.java setAccessibilityLabel:@"Java"];
    [self.drivers setAccessibilityLabel:@"JDBC 驱动"];
    self.extension = Choices(@[@[@"csv", @"CSV"], @[@"txt", @"TXT"]], @"csv");
    self.encoding = Choices(@[@[@"UTF-8", @"UTF-8"], @[@"UTF-16LE", @"UTF-16 LE"]], @"UTF-8");
    self.characterCase = Choices(@[@[@"preserve", @"保持原样"], @[@"upper", @"全部大写"], @[@"lower", @"全部小写"]], @"preserve");
    self.separator = Entry(@",", @"一个字符或 \\t");
    self.delimiter = Entry(@"\"", @"一个字符");
    self.header = [NSButton checkboxWithTitle:@"首行写入字段名称" target:nil action:nil];
    self.header.state = NSControlStateValueOn;
    self.noAccent = [NSButton checkboxWithTitle:@"去除重音符号" target:nil action:nil];
    self.saveTitle = @"生成数据文件…";
    NSView *drivers = SSStack(@[self.drivers, SSButton(@"选择 JAR…", nil, self, @selector(pickDrivers:))],
        NSUserInterfaceLayoutOrientationHorizontal, 7);
    NSView *java = SSStack(@[self.java, SSButton(@"选择…", nil, self, @selector(pickJava:))],
        NSUserInterfaceLayoutOrientationHorizontal, 7);
    NSView *identity = SSStack(@[self.username, self.password], NSUserInterfaceLayoutOrientationHorizontal, 8);
    NSView *format = SSStack(@[FormRow(@"文件类型", self.extension), FormRow(@"编码", self.encoding)],
        NSUserInterfaceLayoutOrientationHorizontal, 10);
    NSView *delimiters = SSStack(@[FormRow(@"字段分隔符", self.separator), FormRow(@"文本限定符", self.delimiter)],
        NSUserInterfaceLayoutOrientationHorizontal, 10);
    [self show:parent title:@"生成 Cube 数据" content:Form(@[
        [NSTextField wrappingLabelWithString:@"根据选中的事实和数据源生成分隔文本文件。数据直接从 JDBC 数据源读取。"],
        list, FormRow(@"连接地址", self.address), FormRow(@"身份", identity), FormRow(@"Schema / 库", self.scope),
        FormRow(@"JDBC 驱动", drivers), FormRow(@"Java", java), self.header, format, delimiters,
        SSStack(@[FormRow(@"字符大小写", self.characterCase), self.noAccent], NSUserInterfaceLayoutOrientationHorizontal, 10),
    ]) width:760];
}
@end

void SSGenerateCubeData(NSWindow *parent, NSDictionary *model, NSString *diagramID) {
    SSCubeDataSheet *sheet = [[SSCubeDataSheet alloc] init];
    sheet.model = model;
    [sheet present:parent diagramID:diagramID];
}

@interface SSWorkbookSheet : SSEditSheet
@property NSArray<NSDictionary *> *sheets;
@property NSDictionary *model;
@property NSPopUpButton *sheet;
@property NSPopUpButton *header;
@property NSPopUpButton *kind;
@property NSPopUpButton *table;
@property NSDictionary<NSString *, NSPopUpButton *> *mapping;
@property NSDictionary<NSString *, NSView *> *mappingRows;
@property NSView *targetRow;
@end

@implementation SSWorkbookSheet
- (void)present:(NSWindow *)parent {
    NSMutableArray *names = [NSMutableArray array];
    for (NSDictionary *sheet in self.sheets) {
        [names addObject:@[[@(names.count) stringValue], SSString(sheet, @"name")]];
    }
    self.sheet = Choices(names, @"0");
    self.sheet.target = self;
    self.sheet.action = @selector(pickSheet:);
    self.header = Choices(@[], @"");
    self.header.target = self;
    self.header.action = @selector(updateMappings:);
    self.kind = Choices(@[@[@"table", @"数据表"], @[@"column", @"字段"]], @"table");
    self.kind.target = self;
    self.kind.action = @selector(updateMappings:);
    NSMutableArray *tables = [NSMutableArray arrayWithObject:@[@"", @"从工作表读取"]]; 
    for (NSDictionary *table in SSArray(self.model, @"tables")) [tables addObject:@[table[@"id"], SSLabel(table)]];
    self.table = Choices(tables, @"");
    self.table.target = self;
    self.table.action = @selector(updateMappings:);
    self.targetRow = FormRow(@"目标表", self.table);
    NSMutableArray *rows = [NSMutableArray arrayWithArray:@[FormRow(@"工作表", self.sheet),
        FormRow(@"表头行", self.header), FormRow(@"导入为", self.kind), self.targetRow]];
    NSArray *properties = @[
        @[@"code", @"标识"], @[@"name", @"显示名"], @[@"table", @"所属表标识"], @[@"owner", @"所有者"],
        @[@"type", @"数据类型"], @[@"comment", @"备注"], @[@"default", @"默认值"],
        @[@"required", @"非空"], @[@"primary", @"主键"]
    ];
    NSMutableDictionary *mapping = [NSMutableDictionary dictionary], *mappingRows = [NSMutableDictionary dictionary];
    for (NSArray *item in properties) {
        NSPopUpButton *selector = Choices(@[], @"");
        mapping[item[0]] = selector;
        NSView *row = FormRow(item[1], selector);
        mappingRows[item[0]] = row;
        [rows addObject:row];
    }
    self.mapping = mapping;
    self.mappingRows = mappingRows;
    [self pickSheet:nil];
    [self show:parent title:@"导入 Excel 工作表" content:Form(rows) width:604];
}
- (NSArray *)sheetRows {
    NSInteger i = self.sheet.indexOfSelectedItem;
    return i >= 0 && i < (NSInteger)self.sheets.count ? SSArray(self.sheets[i], @"rows") : @[];
}
- (void)pickSheet:(id)sender {
    [self.header removeAllItems];
    NSArray *rows = self.sheetRows;
    for (NSUInteger i = 0; i < rows.count; i++) {
        NSArray *row = rows[i];
        NSString *summary = [[row subarrayWithRange:NSMakeRange(0, MIN(3, row.count))] componentsJoinedByString:@" · "];
        if (summary.length > 72) summary = [[summary substringToIndex:[summary rangeOfComposedCharacterSequencesForRange:NSMakeRange(0, 72)].length] stringByAppendingString:@"…"];
        [self.header addItemWithTitle:[NSString stringWithFormat:@"%lu · %@", i+1, summary]];
    }
    [self updateMappings:nil];
}
- (void)updateMappings:(id)sender {
    BOOL columns = [Choice(self.kind) isEqual:@"column"];
    NSArray *preview = self.sheetRows;
    NSInteger i = self.header.indexOfSelectedItem;
    NSArray *headers = i >= 0 && i < (NSInteger)preview.count ? preview[i] : @[];
    NSDictionary *aliases = @{
        @"code":@[@"标识", @"code", @"标识符", @"field", @"column"], @"name":@[@"显示名", @"名称", @"name", @"对象"],
        @"owner":@[@"所有者", @"owner", @"schema"], @"table":@[@"表", @"所属表", @"所属表标识", @"table", @"table_name"],
        @"type":@[@"类型", @"数据类型", @"type", @"datatype", @"data_type"], @"comment":@[@"备注", @"说明", @"comment", @"description"],
        @"default":@[@"默认值", @"default"], @"required":@[@"非空", @"mandatory", @"required", @"not_null"], @"primary":@[@"主键", @"primary", @"pk"],
    };
    self.targetRow.hidden = !columns;
    for (NSString *property in self.mapping) {
        NSPopUpButton *selector = self.mapping[property];
        NSInteger previous = selector.indexOfSelectedItem;
        BOOL keepSelection = sender == self.table || sender == self.kind;
        self.mappingRows[property].hidden = (!columns && [@[@"table", @"type", @"default", @"required", @"primary"] containsObject:property]) ||
            (columns && Choice(self.table).length && [@[@"table", @"owner"] containsObject:property]);
        [selector removeAllItems];
        [selector addItemWithTitle:@"不导入"];
        NSInteger suggested = 0;
        for (NSUInteger j = 0; j < headers.count; j++) {
            NSString *value = Trim(headers[j]);
            [selector addItemWithTitle:[NSString stringWithFormat:@"%lu · %@", j+1, value]];
            selector.lastItem.representedObject = @(j);
            if (!suggested && [aliases[property] containsObject:value.lowercaseString]) suggested = (NSInteger)j+1;
        }
        [selector selectItemAtIndex:keepSelection && previous > 0 && previous < selector.numberOfItems ? previous : suggested];
    }
}
- (void)save:(id)sender {
    NSMutableDictionary *fields = [NSMutableDictionary dictionary];
    for (NSString *key in self.mapping) {
        NSNumber *index = self.mapping[key].selectedItem.representedObject;
        if (index && !self.mappingRows[key].hidden) fields[key] = index;
    }
    NSString *error = self.commit(@{@"sheet":@(self.sheet.indexOfSelectedItem), @"header":@(self.header.indexOfSelectedItem),
        @"object":Choice(self.kind), @"tableID":self.targetRow.hidden ? @"" : Choice(self.table), @"columns":fields});
    if (error) {
        self.message.stringValue = error;
        self.message.hidden = NO;
    } else [self finish];
}
@end

void SSImportWorkbook(NSWindow *parent, NSDictionary *model, NSArray<NSDictionary *> *sheets, SSCommit commit) {
    SSWorkbookSheet *sheet = [[SSWorkbookSheet alloc] init];
    sheet.model = model;
    sheet.sheets = sheets;
    sheet.commit = commit;
    [sheet present:parent];
}

typedef void (^SSRepositoryCompletion)(NSDictionary *result, NSError *error);

static void RepositoryRequest(NSDictionary *connection, NSDictionary *action, NSDictionary *model, SSRepositoryCompletion completion) {
    NSMutableDictionary *request = [@{@"command":@"repository", @"repository":action} mutableCopy];
    if (model) request[@"model"] = model;
    if (connection) {
        request[@"connection"] = connection;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            NSError *error = nil;
            NSDictionary *result = SSRun(request, &error);
            [NSRunLoop.mainRunLoop performBlock:^{ completion(result[@"repository"], error); }];
        });
    } else {
        NSError *error = nil;
        NSDictionary *result = SSRun(request, &error);
        completion(result[@"repository"], error);
    }
}

static NSDictionary *RepositoryBinding(NSString *path, NSDictionary *connection, NSString *branch, NSDictionary *revision) {
    return @{@"path":path ?: @"", @"endpoint":SSString(connection, @"endpoint"), @"branch":branch,
        @"revision":revision[@"id"], @"modelID":revision[@"modelID"]};
}

static BOOL RepositoryMatches(NSDictionary *base, NSString *path, NSDictionary *connection, NSString *modelID) {
    return [SSString(base, @"modelID") isEqual:modelID] &&
           (connection ? [SSString(base, @"endpoint") isEqual:SSString(connection, @"endpoint")] :
                         [SSString(base, @"path") isEqual:path]);
}

static void ShowChangeLists(NSWindow *parent, SSDocument *document, NSString *path, NSDictionary *connection, NSString *branch);
static void ShowLibrary(NSWindow *parent, SSDocument *document, NSString *path, NSDictionary *connection);

@interface SSRepositorySheet : SSEditSheet <NSTableViewDataSource, NSTableViewDelegate>
@property SSDocument *document;
@property NSString *path;
@property NSDictionary *connection;
@property NSString *role;
@property BOOL busy;
@property NSProgressIndicator *progress;
@property NSButton *refreshButton;
@property NSButton *configureButton;
@property NSButton *reviewButton;
@property NSButton *applyGlossaryButton;
@property NSButton *publishGlossaryButton;
@property NSButton *libraryButton;
@property NSString *glossaryRevision;
@property NSTextField *configurationName;
@property NSPopUpButton *configurations;
@property NSString *focusRevision;
@property NSPopUpButton *models;
@property NSPopUpButton *branches;
@property NSTextField *status;
@property NSTextField *summary;
@property NSTextField *branchName;
@property NSPopUpButton *mergeSource;
@property NSTableView *history;
@property NSButton *commitButton;
@property NSButton *checkoutButton;
@property NSButton *lockButton;
@property NSButton *freezeButton;
@property NSButton *compareButton;
@property NSButton *branchButton;
@property NSButton *mergeButton;
@property NSArray *documents;
@property NSArray *versions;
@end

@implementation SSRepositorySheet
- (void)present:(NSWindow *)parent {
    self.models = Choices(@[], @"");
    self.branches = Choices(@[], @"");
    for (NSPopUpButton *picker in @[self.models, self.branches]) {
        picker.target = self;
        picker.action = @selector(selectVersionRange:);
    }
    self.summary = Entry(nil, @"填写修改说明");
    self.branchName = Entry(nil, @"新分支名称");
    [self.branchName setAccessibilityLabel:@"新分支名称"];
    [self.summary setAccessibilityLabel:@"版本说明"];
    self.mergeSource = Choices(@[], @"");
    self.history = EditorTable(self, @[
        @[@"when", @"时间", @154], @[@"author", @"系统用户", @105], @[@"branch", @"提交分支", @100],
        @[@"frozen", @"冻结", @57], @[@"message", @"版本说明", @270],
    ], @"仓库版本历史");
    NSScrollView *scroll = SSScroll(self.history, YES);
    [scroll.heightAnchor constraintEqualToConstant:210].active = YES;
    NSString *folder = self.connection ? SSString(self.connection, @"endpoint") : self.path.lastPathComponent;
    NSTextField *location = SSLabelField(folder, 12, NSFontWeightSemibold, NSColor.secondaryLabelColor);
    location.toolTip = self.path ?: folder;
    self.status = [NSTextField wrappingLabelWithString:@""];
    self.status.textColor = NSColor.secondaryLabelColor;
    self.refreshButton = SSButton(@"刷新", @"arrow.clockwise", self, @selector(refresh:));
    self.reviewButton = SSButton(@"变更列表…", @"tray.full", self, @selector(openChanges:));
    self.applyGlossaryButton = SSButton(@"应用已发布术语", @"text.book.closed", self, @selector(usePublishedGlossary:));
    self.publishGlossaryButton = SSButton(@"发布当前模型的术语", nil, self, @selector(publishGlossary:));
    self.libraryButton = SSButton(@"企业模型库…", @"books.vertical", self, @selector(openLibrary:));
    self.configurationName = Entry(nil, @"配置名称");
    [self.configurationName setAccessibilityLabel:@"配置名称"];
    self.configureButton = SSButton(@"保存分支配置", nil, self, @selector(configure:));
    self.configurations = Choices(@[], @"");
    self.configurations.target = self;
    self.configurations.action = @selector(openConfiguration:);
    [self.configurations setAccessibilityLabel:@"版本配置"];
    self.progress = [[NSProgressIndicator alloc] init];
    self.progress.style = NSProgressIndicatorStyleSpinning;
    self.progress.controlSize = NSControlSizeSmall;
    self.progress.displayedWhenStopped = NO;
    self.checkoutButton = SSButton(@"签出版本", @"arrow.down.doc", self, @selector(checkout:));
    self.compareButton = SSButton(@"比较版本", nil, self, @selector(compare:));
    self.lockButton = SSButton(@"锁定分支", @"lock", self, @selector(toggleLock:));
    self.freezeButton = SSButton(@"冻结版本", nil, self, @selector(freeze:));
    self.commitButton = SSButton(@"签入当前模型", @"arrow.up.doc", self, @selector(commitCurrent:));
    self.branchButton = SSButton(@"创建分支", nil, self, @selector(createBranch:));
    self.mergeButton = SSButton(@"合并至当前分支", nil, self, @selector(merge:));
    NSStackView *versionActions = SSStack(@[self.refreshButton, self.checkoutButton, self.compareButton, self.lockButton, self.freezeButton, self.reviewButton, self.progress], NSUserInterfaceLayoutOrientationHorizontal, 7);
    [self show:parent title:self.connection ? @"远程模型仓库" : @"本地模型仓库" content:Form(@[
        FormRow(self.connection ? @"服务器" : @"目录", location), FormRow(@"模型", self.models), FormRow(@"分支", self.branches),
        scroll, versionActions,
        FormRow(@"版本说明", SSStack(@[self.summary, self.commitButton], NSUserInterfaceLayoutOrientationHorizontal, 7)),
        FormRow(@"分支操作", SSStack(@[self.branchName, self.branchButton, self.mergeSource, self.mergeButton], NSUserInterfaceLayoutOrientationHorizontal, 7)),
        FormRow(@"版本配置", SSStack(@[self.configurationName, self.configureButton, self.configurations], NSUserInterfaceLayoutOrientationHorizontal, 7)),
        FormRow(@"共享资源", SSStack(@[self.libraryButton, self.applyGlossaryButton, self.publishGlossaryButton], NSUserInterfaceLayoutOrientationHorizontal, 7)),
        self.status,
    ]) width:792];
    [self refresh:nil];
}
- (void)request:(NSString *)operation extra:(NSDictionary *)extra includeCurrent:(BOOL)includeCurrent done:(void (^)(NSDictionary *result))done {
    if (self.busy) return;
    self.busy = YES;
    [self.progress startAnimation:nil];
    [self updateVersionControls];
    NSMutableDictionary *payload = [@{@"operation":operation, @"path":self.path ?: @"", @"modelID":Choice(self.models), @"branch":Choice(self.branches)} mutableCopy];
    [payload addEntriesFromDictionary:extra ?: @{}];
    RepositoryRequest(self.connection, payload, includeCurrent ? self.document.model : nil, ^(NSDictionary *result, NSError *error) {
        if (!self.window.sheetParent) return;
        self.busy = NO;
        [self.progress stopAnimation:nil];
        [self updateVersionControls];
        self.message.hidden = result != nil;
        if (!result) self.message.stringValue = error.localizedDescription ?: @"仓库操作失败。";
        else done(result);
    });
}
- (NSDictionary *)currentBranch {
    return SSRow(self.documents, Choice(self.models))[@"branches"][Choice(self.branches)];
}
- (NSDictionary *)selectedVersion {
    NSInteger row = self.history.selectedRow;
    return row >= 0 && row < (NSInteger)self.versions.count ? self.versions[row] : nil;
}
- (void)replaceItems:(NSPopUpButton *)picker choices:(NSArray *)choices selected:(NSString *)selected {
    [picker removeAllItems];
    for (NSArray *choice in choices) {
        NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:choice[1] action:nil keyEquivalent:@""];
        item.representedObject = choice[0];
        [picker.menu addItem:item];
        if ([choice[0] isEqual:selected]) [picker selectItem:item];
    }
}
- (void)refresh:(id)sender {
    [self request:@"catalog" extra:nil includeCurrent:NO done:^(NSDictionary *catalog) {
        NSString *current = SSString(self.document.model, @"documentID"), *modelID = Choice(self.models);
        self.documents = SSArray(catalog, @"documents");
        NSMutableArray *names = [NSMutableArray array];
        if (!SSRow(self.documents, current)) {
            [names addObject:@[current, [SSString(self.document.model, @"name") stringByAppendingString:@"（尚未签入）"]]];
        }
        for (NSDictionary *document in self.documents) {
            NSString *label = SSString(document, @"name");
            if ([document[@"id"] isEqual:current]) label = [label stringByAppendingString:@"（当前窗口）"];
            [names addObject:@[document[@"id"], label]];
        }
        [self replaceItems:self.models choices:names selected:modelID.length ? modelID : current];
        [self loadBranch:Choice(self.branches)];
    }];
}
- (void)selectVersionRange:(id)sender {
    [self loadBranch:sender == self.models ? @"" : Choice(self.branches)];
}
- (void)loadBranch:(NSString *)requested {
    NSDictionary *branches = SSRow(self.documents, Choice(self.models))[@"branches"];
    NSString *known = RepositoryMatches(self.document.repositoryBase, self.path, self.connection, Choice(self.models)) ?
        SSString(self.document.repositoryBase, @"branch") : @"";
    NSString *selected = Choice(self.branches);
    NSString *want = branches[requested] ? requested : branches[known] ? known : branches[selected] ? selected : @"main";
    NSMutableArray *names = [NSMutableArray array];
    for (NSString *branch in [branches.allKeys sortedArrayUsingSelector:@selector(localizedStandardCompare:)]) [names addObject:@[branch, branch]];
    [self replaceItems:self.branches choices:names.count ? names : @[@[@"main", @"main"]] selected:want];
    [self request:@"catalog" extra:nil includeCurrent:NO done:^(NSDictionary *catalog) {
        self.documents = SSArray(catalog, @"documents");
        self.versions = SSArray(catalog, @"history");
        self.role = SSString(catalog, @"role");
        self.glossaryRevision = SSString(catalog, @"glossaryID");
        [self.history reloadData];
        if (self.versions.count) {
            NSUInteger index = [self.versions indexOfObjectPassingTest:^BOOL(NSDictionary *v, NSUInteger i, BOOL *stop) {
                return [v[@"id"] isEqual:self.focusRevision];
            }];
            [self.history selectRowIndexes:[NSIndexSet indexSetWithIndex:index == NSNotFound ? 0 : index] byExtendingSelection:NO];
        }
        self.focusRevision = nil;
        NSMutableArray *sources = [NSMutableArray arrayWithObject:@[@"", @"来源分支"]];
        for (NSString *branch in [branches.allKeys sortedArrayUsingSelector:@selector(localizedStandardCompare:)]) {
            if (![branch isEqual:Choice(self.branches)]) [sources addObject:@[branch, branch]];
        }
        [self replaceItems:self.mergeSource choices:sources selected:@""];
        self.lockButton.title = SSString(self.currentBranch, @"lockedBy").length ? @"解除锁定" : @"锁定分支";
        [self.configurations removeAllItems];
        [self.configurations addItemWithTitle:@"查看已保存配置"];
        for (NSDictionary *configuration in SSArray(catalog, @"configurations")) {
            NSMenuItem *root = [[NSMenuItem alloc] initWithTitle:SSString(configuration, @"name") action:nil keyEquivalent:@""];
            root.submenu = [[NSMenu alloc] initWithTitle:root.title];
            for (NSDictionary *ref in SSArray(configuration, @"versions")) {
                NSString *name = SSString(SSRow(self.documents, SSString(ref, @"modelID")), @"name");
                NSString *title = [NSString stringWithFormat:@"%@ · %@ · %@", name, SSString(ref, @"branch"),
                    [SSString(ref, @"revision") substringToIndex:MIN(8, SSString(ref, @"revision").length)]];
                NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:@selector(openConfiguration:) keyEquivalent:@""];
                item.target = self;
                item.representedObject = ref;
                [root.submenu addItem:item];
            }
            [self.configurations.menu addItem:root];
        }
        [self updateVersionControls];
    }];
}
- (void)tableViewSelectionDidChange:(NSNotification *)note { [self updateVersionControls]; }
- (void)updateVersionControls {
    BOOL ready = !self.busy;
    BOOL writable = [@[@"Write", @"Full"] containsObject:self.role ?: @""];
    self.refreshButton.enabled = ready;
    self.models.enabled = ready;
    self.branches.enabled = ready;
    self.configurations.enabled = ready;
    self.configureButton.enabled = ready && writable && self.versions.count > 0;
    self.reviewButton.enabled = ready && self.role.length && ![self.role isEqual:@"Read"];
    self.applyGlossaryButton.enabled = ready && self.glossaryRevision.length;
    self.libraryButton.enabled = ready && self.role.length > 0;
    self.publishGlossaryButton.enabled = ready && self.role.length && (!self.connection || [self.role isEqual:@"Full"]) &&
        SSArray(self.document.model[@"glossary"], @"terms").count > 0;
    self.mergeButton.enabled = ready && writable && self.mergeSource.numberOfItems > 1;
    self.lockButton.enabled = ready && writable && self.versions.count > 0;
    NSDictionary *version = self.selectedVersion;
    self.checkoutButton.enabled = ready && version != nil;
    self.branchButton.enabled = ready && writable && version != nil;
    self.freezeButton.enabled = ready && writable && version && ![version[@"frozen"] boolValue];
    NSString *current = SSString(self.document.model, @"documentID");
    BOOL same = [Choice(self.models) isEqual:current];
    self.compareButton.enabled = ready && version && same;
    NSDictionary *base = self.document.repositoryBase;
    BOOL bound = RepositoryMatches(base, self.path, self.connection, current) && [base[@"branch"] isEqual:Choice(self.branches)];
    BOOL currentHead = [base[@"revision"] isEqual:self.currentBranch[@"head"]];
    self.commitButton.enabled = ready && writable && same && (!self.versions.count || (bound && currentHead));
    NSMutableArray *status = [NSMutableArray array];
    if (self.connection && self.role.length) [status addObject:[NSString stringWithFormat:@"%@ · %@", SSString(self.connection, @"user"), self.role]];
    NSString *lock = SSString(self.currentBranch, @"lockedBy");
    if (lock.length) [status addObject:[NSString stringWithFormat:@"%@ 持有分支锁", lock]];
    if (same && self.versions.count && !bound) [status addObject:@"签出所选分支以建立工作副本。"];
    if (same && bound && !currentHead) [status addObject:@"分支已有新版本。比较修改后可在新签出的工作副本继续编辑。"];
    self.status.stringValue = [status componentsJoinedByString:@"  "];
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table { return self.versions.count; }
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSDictionary *version = self.versions[row];
    NSString *value = SSString(version, column.identifier);
    if ([column.identifier isEqual:@"frozen"]) value = [version[@"frozen"] boolValue] ? @"是" : @"";
    if ([column.identifier isEqual:@"when"]) {
        NSISO8601DateFormatter *parser = [[NSISO8601DateFormatter alloc] init];
        parser.formatOptions = NSISO8601DateFormatWithInternetDateTime | NSISO8601DateFormatWithFractionalSeconds;
        NSDate *date = [parser dateFromString:value];
        if (!date) {
            parser.formatOptions = NSISO8601DateFormatWithInternetDateTime;
            date = [parser dateFromString:value];
        }
        if (date) value = [NSDateFormatter localizedStringFromDate:date dateStyle:NSDateFormatterShortStyle timeStyle:NSDateFormatterMediumStyle];
    }
    NSTextField *label = SSLabelField(value, 12, NSFontWeightRegular, NSColor.labelColor);
    label.toolTip = value;
    return label;
}
- (void)commitCurrent:(id)sender {
    NSDictionary *base = self.document.repositoryBase;
    NSString *revision = RepositoryMatches(base, self.path, self.connection, Choice(self.models)) && [base[@"branch"] isEqual:Choice(self.branches)] ?
        SSString(base, @"revision") : @"";
    [self request:@"commit" extra:@{@"message":Trim(self.summary.stringValue), @"base":revision} includeCurrent:YES done:^(NSDictionary *result) {
        self.document.repositoryBase = RepositoryBinding(self.path, self.connection, Choice(self.branches), result[@"revision"]);
        [self.document updateChangeCount:NSChangeDone];
        self.summary.stringValue = @"";
        [self refresh:nil];
    }];
}
- (void)checkout:(id)sender {
    [self request:@"checkout" extra:@{@"revision":SSString(self.selectedVersion, @"id")} includeCurrent:NO done:^(NSDictionary *result) {
        SSDocument *document = [(id<SSModelPresenter>)NSApp.delegate presentModel:result[@"model"]];
        document.repositoryBase = RepositoryBinding(self.path, self.connection, Choice(self.branches), result[@"revision"]);
        [self finish];
    }];
}
- (void)compare:(id)sender {
    [self request:@"checkout" extra:@{@"revision":SSString(self.selectedVersion, @"id")} includeCurrent:NO done:^(NSDictionary *result) {
        NSError *error = nil;
        NSData *data = [NSJSONSerialization dataWithJSONObject:result[@"model"] options:0 error:&error];
        NSString *serialized = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
        NSDictionary *diff = serialized ? SSRun(@{@"command":@"compare", @"model":self.document.model, @"value":serialized}, &error) : nil;
        if (!diff) {
            self.message.stringValue = error.localizedDescription ?: @"读取模型版本失败。";
            self.message.hidden = NO;
            return;
        }
        NSWindow *parent = self.window.sheetParent;
        SSDocument *document = self.document;
        [self finishThen:^{
            SSShowComparison(parent, SSArray(diff, @"changes"), ^NSString *(NSDictionary *options) {
                NSError *mergeError = nil;
                NSDictionary *merged = SSRun(@{@"command":@"merge", @"model":document.model, @"value":serialized,
                    @"changeIDs":SSArray(options, @"changeIDs")}, &mergeError);
                if (!merged) return mergeError.localizedDescription;
                [document replaceModel:merged[@"model"] actionName:@"合并仓库版本"];
                return nil;
            });
        }];
    }];
}
- (void)createBranch:(id)sender {
    [self request:@"branch" extra:@{@"target":Trim(self.branchName.stringValue), @"revision":SSString(self.selectedVersion, @"id")}
        includeCurrent:NO done:^(NSDictionary *result) {
            self.branchName.stringValue = @"";
            [self refresh:nil];
        }];
}
- (void)merge:(id)sender {
    [self request:@"merge" extra:@{@"target":Choice(self.mergeSource), @"base":SSString(self.currentBranch, @"head")}
        includeCurrent:NO done:^(NSDictionary *result) { [self refresh:nil]; }];
}
- (void)toggleLock:(id)sender {
    NSString *operation = SSString(self.currentBranch, @"lockedBy").length ? @"unlock" : @"lock";
    [self request:operation extra:@{@"base":SSString(self.currentBranch, @"head")} includeCurrent:NO done:^(NSDictionary *result) { [self refresh:nil]; }];
}
- (void)freeze:(id)sender {
    [self request:@"freeze" extra:@{@"revision":SSString(self.selectedVersion, @"id"), @"base":SSString(self.currentBranch, @"head")}
        includeCurrent:NO done:^(NSDictionary *result) { [self refresh:nil]; }];
}
- (void)configure:(id)sender {
    [self request:@"configure" extra:@{@"target":Trim(self.configurationName.stringValue)}
        includeCurrent:NO done:^(NSDictionary *result) {
            self.configurationName.stringValue = @"";
            [self refresh:nil];
        }];
}
- (void)openConfiguration:(id)sender {
    if (![sender isKindOfClass:NSMenuItem.class]) return;
    NSDictionary *ref = [sender representedObject];
    for (NSMenuItem *item in self.models.itemArray) {
        if ([item.representedObject isEqual:ref[@"modelID"]]) {
            [self.models selectItem:item];
            self.focusRevision = ref[@"revision"];
            [self loadBranch:ref[@"branch"]];
            break;
        }
    }
    [self.configurations selectItemAtIndex:0];
}
- (void)openChanges:(id)sender {
    NSWindow *parent = self.window.sheetParent;
    NSString *branch = Choice(self.branches);
    [self finishThen:^{ ShowChangeLists(parent, self.document, self.path, self.connection, branch); }];
}
- (void)usePublishedGlossary:(id)sender {
    [self request:@"glossary" extra:nil includeCurrent:NO done:^(NSDictionary *result) {
        NSError *error = nil;
        NSDictionary *applied = SSRun(@{@"command":@"setGlossary", @"model":self.document.model, @"glossary":result[@"glossary"][@"glossary"]}, &error);
        if (!applied) {
            self.message.stringValue = error.localizedDescription ?: @"无法应用仓库术语表。";
            self.message.hidden = NO;
            return;
        }
        [self.document replaceModel:applied[@"model"] actionName:@"应用仓库术语表"];
        self.status.stringValue = @"已应用仓库术语表。";
    }];
}
- (void)publishGlossary:(id)sender {
    [self request:@"publishGlossary" extra:@{@"base":self.glossaryRevision ?: @"", @"glossary":self.document.model[@"glossary"]}
        includeCurrent:NO done:^(NSDictionary *result) { [self refresh:nil]; }];
}
- (void)openLibrary:(id)sender {
    NSWindow *parent = self.window.sheetParent;
    [self finishThen:^{ ShowLibrary(parent, self.document, self.path, self.connection); }];
}
- (void)save:(id)sender { [self finish]; }
@end

@interface SSLibrarySheet : SSEditSheet <NSTableViewDataSource, NSTableViewDelegate>
@property SSDocument *document;
@property NSString *path;
@property NSDictionary *connection;
@property NSArray *items;
@property NSTableView *table;
@property NSTextField *summary;
@property NSButton *openButton;
@property NSButton *historyButton;
@property NSPopUpButton *version;
@property NSArray<NSButton *> *publishButtons;
@property BOOL mayPublish;
@property BOOL busy;
- (void)present:(NSWindow *)parent;
@end

@implementation SSLibrarySheet
- (void)present:(NSWindow *)parent {
    self.table = EditorTable(self, @[@[@"name", @"名称", @218], @[@"kind", @"类型", @105],
        @[@"author", @"发布者", @96], @[@"message", @"版本说明", @248]], @"企业模型库");
    NSScrollView *scroll = SSScroll(self.table, YES);
    [scroll.heightAnchor constraintEqualToConstant:230].active = YES;
    self.openButton = SSButton(@"打开", @"arrow.down.doc", self, @selector(openItem:));
    self.historyButton = SSButton(@"载入版本历史", @"clock.arrow.circlepath", self, @selector(loadHistory:));
    self.version = Choices(@[], @"");
    NSButton *reference = SSButton(@"发布当前参考模型", nil, self, @selector(publish:));
    reference.identifier = @"reference";
    NSButton *modelTemplate = SSButton(@"发布当前模型为模板", nil, self, @selector(publish:));
    modelTemplate.identifier = @"template";
    NSButton *file = SSButton(@"发布文件…", nil, self, @selector(publish:));
    file.identifier = @"file";
    self.publishButtons = @[reference, modelTemplate, file];
    self.summary = Entry(nil, @"填写版本说明");
    NSStackView *publish = SSStack(self.publishButtons, NSUserInterfaceLayoutOrientationHorizontal, 7);
    [self show:parent title:@"企业模型库" content:Form(@[scroll,
        FormRow(@"资源版本", self.version),
        SSStack(@[SSButton(@"刷新", @"arrow.clockwise", self, @selector(refresh:)), self.historyButton, FlexibleSpacer(), self.openButton],
            NSUserInterfaceLayoutOrientationHorizontal, 7),
        FormRow(@"版本说明", self.summary), publish]) width:736];
    [self refresh:nil];
}
- (NSDictionary *)selection {
    NSInteger index = self.table.selectedRow;
    return index >= 0 && index < (NSInteger)self.items.count ? self.items[index] : nil;
}
- (void)updateControls {
    NSDictionary *item = self.selection;
    self.openButton.enabled = item && !self.busy;
    self.historyButton.enabled = self.openButton.enabled;
    self.version.enabled = self.openButton.enabled && self.version.numberOfItems > 1;
    self.openButton.title = [item[@"kind"] isEqual:@"file"] ? @"下载文件…" :
        [item[@"kind"] isEqual:@"template"] ? @"从模板新建模型" : @"打开参考模型";
    for (NSButton *button in self.publishButtons) button.enabled = self.mayPublish && !self.busy;
    self.summary.enabled = self.mayPublish && !self.busy;
}
- (void)request:(NSString *)operation fields:(NSDictionary *)fields model:(NSDictionary *)model done:(void (^)(NSDictionary *result))done {
    if (self.busy) return;
    self.busy = YES;
    [self updateControls];
    NSMutableDictionary *action = [@{@"operation":operation, @"path":self.path ?: @""} mutableCopy];
    [action addEntriesFromDictionary:fields ?: @{}];
    RepositoryRequest(self.connection, action, model, ^(NSDictionary *result, NSError *error) {
        if (!self.window.sheetParent) return;
        self.busy = NO;
        self.message.hidden = result != nil;
        self.message.stringValue = error.localizedDescription ?: @"";
        [self updateControls];
        if (result) done(result);
    });
}
- (void)refresh:(id)sender {
    NSDictionary *previous = self.selection;
    [self request:@"library" fields:nil model:nil done:^(NSDictionary *result) {
        self.mayPublish = !self.connection || [result[@"role"] isEqual:@"Full"];
        self.items = SSArray(result, @"library");
        [self.table reloadData];
        if (self.items.count) {
            NSUInteger row = [self.items indexOfObjectPassingTest:^BOOL(NSDictionary *item, NSUInteger i, BOOL *stop) {
                return [item[@"kind"] isEqual:previous[@"kind"]] && [item[@"name"] isEqual:previous[@"name"]];
            }];
            [self.table selectRowIndexes:[NSIndexSet indexSetWithIndex:row == NSNotFound ? 0 : row] byExtendingSelection:NO];
        }
        [self resetVersionPicker];
        [self updateControls];
    }];
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table { return self.items.count; }
- (void)tableViewSelectionDidChange:(NSNotification *)note {
    [self resetVersionPicker];
    [self updateControls];
}
- (void)resetVersionPicker {
    [self.version removeAllItems];
    NSDictionary *item = self.selection;
    if (!item) return;
    [self.version addItemWithTitle:@"最新发布"];
    self.version.lastItem.representedObject = item[@"revision"];
}
- (void)loadHistory:(id)sender {
    NSDictionary *item = self.selection;
    if (!item) return;
    NSDictionary *key = @{@"kind":item[@"kind"], @"name":item[@"name"]};
    [self request:@"libraryHistory" fields:@{@"library":key} model:nil done:^(NSDictionary *result) {
        if (![self.selection isEqual:item]) return;
        [self.version removeAllItems];
        NSDateFormatter *dates = [NSDateFormatter new];
        dates.dateStyle = NSDateFormatterShortStyle;
        dates.timeStyle = NSDateFormatterShortStyle;
        NSISO8601DateFormatter *iso = [NSISO8601DateFormatter new];
        iso.formatOptions = NSISO8601DateFormatWithInternetDateTime | NSISO8601DateFormatWithFractionalSeconds;
        for (NSDictionary *entry in [SSArray(result, @"libraryHistory") reverseObjectEnumerator]) {
            NSString *revision = SSString(entry, @"revision");
            NSDate *date = [iso dateFromString:SSString(entry, @"when")];
            NSString *title = [NSString stringWithFormat:@"%@ · %@ · %@", revision.length >= 8 ? [revision substringToIndex:8] : revision,
                date ? [dates stringFromDate:date] : SSString(entry, @"when"), SSString(entry, @"message")];
            [self.version addItemWithTitle:title];
            self.version.lastItem.representedObject = revision;
        }
        [self updateControls];
    }];
}
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSDictionary *item = self.items[row];
    NSString *value = SSString(item, column.identifier);
    if ([column.identifier isEqual:@"kind"]) value = @{@"reference":@"参考模型", @"template":@"模型模板", @"file":@"共享文件"}[value] ?: value;
    NSTextField *label = SSLabelField(value, 12, NSFontWeightRegular, NSColor.labelColor);
    label.toolTip = value;
    return label;
}
- (void)sendPublication:(NSString *)kind name:(NSString *)name data:(NSData *)data {
    NSString *base = @"";
    for (NSDictionary *item in self.items) {
        if ([item[@"kind"] isEqual:kind] && [SSString(item, @"name") caseInsensitiveCompare:name] == NSOrderedSame) {
            base = SSString(item, @"revision");
            break;
        }
    }
    NSMutableDictionary *fields = [@{@"library":@{@"kind":kind, @"name":name}, @"base":base,
        @"message":Trim(self.summary.stringValue)} mutableCopy];
    if (data) fields[@"data"] = [data base64EncodedStringWithOptions:0];
    [self request:@"publishLibrary" fields:fields model:data ? nil : self.document.model done:^(NSDictionary *result) {
        self.summary.stringValue = @"";
        [self refresh:nil];
    }];
}
- (void)publish:(NSButton *)sender {
    [self.window makeFirstResponder:nil];
    if (!Trim(self.summary.stringValue).length) {
        self.message.stringValue = @"请填写版本说明。";
        self.message.hidden = NO;
        return;
    }
    NSString *kind = sender.identifier;
    if (![kind isEqual:@"file"]) {
        [self sendPublication:kind name:Trim(SSString(self.document.model, @"name")) data:nil];
        return;
    }
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSError *error = nil;
        NSNumber *size = nil;
        NSData *data = nil;
        if ([panel.URL getResourceValue:&size forKey:NSURLFileSizeKey error:&error] && size.unsignedLongLongValue <= 8*1024*1024) {
            data = [NSData dataWithContentsOfURL:panel.URL options:NSDataReadingMappedIfSafe error:&error];
        }
        if (!data.length || data.length > 8*1024*1024) {
            SSShowError(self.window, error ?: SSError(@"请选择大小在 8 MB 以内的非空文件。"));
            return;
        }
        [self sendPublication:kind name:panel.URL.lastPathComponent data:data];
    }];
}
- (void)openItem:(id)sender {
    NSDictionary *item = self.selection;
    if (!item) return;
    [self request:@"readLibrary" fields:@{@"library":@{@"kind":item[@"kind"], @"name":item[@"name"]},
        @"revision":Choice(self.version)} model:nil done:^(NSDictionary *result) {
        if (result[@"model"]) {
            [(id<SSModelPresenter>)NSApp.delegate presentModel:result[@"model"]];
            return;
        }
        NSData *data = [[NSData alloc] initWithBase64EncodedString:SSString(result, @"data") options:0];
        NSSavePanel *panel = [NSSavePanel savePanel];
        panel.nameFieldStringValue = SSString(item, @"name");
        [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
            if (response != NSModalResponseOK) return;
            NSError *error = nil;
            if (![data writeToURL:panel.URL options:NSDataWritingAtomic error:&error]) SSShowError(self.window, error);
        }];
    }];
}
- (void)save:(id)sender { [self finish]; }
@end

static void ShowLibrary(NSWindow *parent, SSDocument *document, NSString *path, NSDictionary *connection) {
    SSLibrarySheet *sheet = [[SSLibrarySheet alloc] init];
    sheet.document = document;
    sheet.path = path;
    sheet.connection = connection;
    [sheet present:parent];
}

static void ShowRepository(NSWindow *parent, SSDocument *document, NSString *path, NSDictionary *connection) {
    SSRepositorySheet *sheet = [[SSRepositorySheet alloc] init];
    sheet.document = document;
    sheet.path = path;
    sheet.connection = connection;
    [sheet present:parent];
}

void SSShowRepository(NSWindow *parent, SSDocument *document, NSString *path) {
    ShowRepository(parent, document, path, nil);
}

@interface SSChangeListSheet : SSEditSheet
@property SSDocument *document;
@property NSString *path;
@property NSDictionary *connection;
@property NSString *branch;
@property NSString *role;
@property NSArray *lists;
@property NSPopUpButton *listPicker;
@property NSPopUpButton *versions;
@property NSTextField *listName;
@property NSTextField *note;
@property NSTextField *detail;
@property NSButton *stageButton;
@property NSButton *submitButton;
@property NSButton *viewButton;
@property NSArray<NSButton *> *decisions;
@property BOOL busy;
- (void)present:(NSWindow *)parent;
@end

@implementation SSChangeListSheet
- (void)present:(NSWindow *)parent {
    self.listPicker = Choices(@[], @"");
    self.listPicker.target = self;
    self.listPicker.action = @selector(selectList:);
    self.versions = Choices(@[], @"");
    self.versions.target = self;
    self.versions.action = @selector(updateActions:);
    self.listName = Entry(nil, @"新变更列表标题");
    self.note = Entry(nil, @"版本说明、提交说明或审查意见");
    self.detail = [NSTextField wrappingLabelWithString:@""];
    self.detail.textColor = NSColor.secondaryLabelColor;
    self.stageButton = SSButton(@"加入当前模型", @"plus", self, @selector(performAction:));
    self.stageButton.identifier = @"stage";
    self.submitButton = SSButton(@"提交审查", @"paperplane", self, @selector(performAction:));
    self.submitButton.identifier = @"submit";
    self.viewButton = SSButton(@"打开待审版本", @"doc", self, @selector(openVersion:));
    NSMutableArray *decisions = [NSMutableArray array];
    for (NSArray *choice in @[@[@"approve", @"批准"], @[@"return", @"退回"], @[@"reject", @"拒绝"]]) {
        NSButton *button = SSButton(choice[1], nil, self, @selector(performAction:));
        button.identifier = choice[0];
        [decisions addObject:button];
    }
    self.decisions = decisions;
    NSButton *back = SSButton(@"返回仓库", @"chevron.left", self, @selector(back:));
    NSButton *refresh = SSButton(@"刷新", @"arrow.clockwise", self, @selector(refresh:));
    NSString *context = [NSString stringWithFormat:@"%@ · %@", SSString(self.document.model, @"name"), self.branch];
    [self show:parent title:@"变更列表" content:Form(@[
        FormRow(@"当前模型", SSLabelField(context, 13, NSFontWeightMedium, NSColor.labelColor)),
        FormRow(@"变更列表", self.listPicker), FormRow(@"标题", self.listName),
        FormRow(@"待审模型", SSStack(@[self.versions, self.viewButton], NSUserInterfaceLayoutOrientationHorizontal, 7)),
        FormRow(@"说明", self.note), self.detail,
        SSStack(@[back, refresh, FlexibleSpacer(), self.stageButton, self.submitButton], NSUserInterfaceLayoutOrientationHorizontal, 7),
        SSStack(decisions, NSUserInterfaceLayoutOrientationHorizontal, 7),
    ]) width:720];
    [self refresh:nil];
}
- (NSDictionary *)selectedList { return SSRow(self.lists, Choice(self.listPicker)); }
- (NSString *)author { return self.connection ? SSString(self.connection, @"user") : NSUserName(); }
- (void)request:(NSDictionary *)action snapshot:(NSDictionary *)snapshot done:(void (^)(NSDictionary *))done {
    if (self.busy) return;
    self.busy = YES;
    [self updateActions];
    NSMutableDictionary *payload = [@{@"path":self.path ?: @"", @"branch":self.branch} mutableCopy];
    [payload addEntriesFromDictionary:action];
    RepositoryRequest(self.connection, payload, snapshot, ^(NSDictionary *result, NSError *error) {
        if (!self.window.sheetParent) return;
        self.busy = NO;
        [self updateActions];
        self.message.hidden = result != nil;
        if (!result) self.message.stringValue = error.localizedDescription ?: @"无法处理变更列表。";
        else done(result);
    });
}
- (void)refresh:(id)sender { [self refreshSelecting:Choice(self.listPicker)]; }
- (void)refreshSelecting:(NSString *)selection {
    [self request:@{@"operation":@"catalog"} snapshot:nil done:^(NSDictionary *result) {
        self.role = SSString(result, @"role");
        self.lists = SSArray(result, @"changeLists");
        [self.listPicker removeAllItems];
        [self.listPicker addItemWithTitle:@"新变更列表"];
        NSDictionary *statuses = @{@"draft":@"草稿", @"submitted":@"待审", @"returned":@"已退回", @"approved":@"已批准", @"rejected":@"已拒绝"};
        for (NSDictionary *list in self.lists) {
            NSString *name = [NSString stringWithFormat:@"%@ · %@ · %@", list[@"title"], list[@"author"], statuses[list[@"status"]]];
            NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:name action:nil keyEquivalent:@""];
            item.representedObject = list[@"id"];
            [self.listPicker.menu addItem:item];
            if ([list[@"id"] isEqual:selection]) [self.listPicker selectItem:item];
        }
        [self selectList:nil];
    }];
}
- (void)selectList:(id)sender {
    NSDictionary *list = self.selectedList;
    [self.versions removeAllItems];
    for (NSDictionary *version in SSArray(list, @"versions")) {
        NSString *title = [NSString stringWithFormat:@"%@ · %@ · %@", version[@"name"], version[@"branch"], version[@"message"]];
        NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:nil keyEquivalent:@""];
        item.representedObject = version[@"id"];
        [self.versions.menu addItem:item];
    }
    if (self.versions.numberOfItems) [self.versions selectItemAtIndex:0];
    NSMutableArray *notes = [NSMutableArray array];
    for (NSString *key in @[@"comment", @"decision"]) {
        NSString *note = SSString(list, key);
        if (note.length) [notes addObject:note];
    }
    self.detail.stringValue = [notes componentsJoinedByString:@"\n"];
    [self updateActions];
}
- (void)updateActions:(id)sender { [self updateActions]; }
- (void)updateActions {
    NSDictionary *list = self.selectedList;
    BOOL owns = [list[@"author"] isEqual:self.author], ready = !self.busy;
    BOOL draft = owns && [@[@"draft", @"returned"] containsObject:SSString(list, @"status")];
    BOOL review = !owns && [list[@"status"] isEqual:@"submitted"] && [@[@"Write", @"Full"] containsObject:self.role ?: @""];
    self.listPicker.enabled = ready;
    self.versions.enabled = ready;
    self.listName.enabled = !list && ready;
    self.note.enabled = ready;
    self.stageButton.enabled = ready && self.role.length && (![self.role isEqual:@"Read"]) && (!list || draft);
    self.submitButton.enabled = ready && draft;
    self.viewButton.enabled = ready && Choice(self.versions).length > 0;
    for (NSButton *button in self.decisions) button.enabled = ready && review;
}
- (void)performAction:(NSButton *)sender {
    NSString *operation = sender.identifier;
    NSDictionary *snapshot = [operation isEqual:@"stage"] ? self.document.model : nil;
    NSString *modelID = SSString(snapshot, @"documentID");
    NSDictionary *binding = self.document.repositoryBase;
    NSString *base = RepositoryMatches(binding, self.path, self.connection, modelID) && [binding[@"branch"] isEqual:self.branch] ?
        SSString(binding, @"revision") : @"";
    NSDictionary *action = @{@"operation":operation, @"changeList":Choice(self.listPicker), @"modelID":modelID, @"base":base,
        @"target":Trim(self.listName.stringValue), @"message":Trim(self.note.stringValue)};
    [self request:action snapshot:snapshot done:^(NSDictionary *result) {
        self.note.stringValue = @"";
        [self refreshSelecting:SSString(result[@"changeList"], @"id")];
    }];
}
- (void)openVersion:(id)sender {
    NSDictionary *list = self.selectedList, *version = SSRow(SSArray(list, @"versions"), Choice(self.versions));
    if (!version) return;
    [self request:@{@"operation":@"review", @"changeList":list[@"id"], @"revision":version[@"id"],
        @"modelID":version[@"modelID"], @"branch":version[@"branch"]} snapshot:nil done:^(NSDictionary *result) {
        SSDocument *doc = [(id<SSModelPresenter>)NSApp.delegate presentModel:result[@"model"]];
        if ([list[@"author"] isEqual:self.author] && SSString(version, @"parent").length) {
            doc.repositoryBase = RepositoryBinding(self.path, self.connection, version[@"branch"], @{@"id":version[@"parent"], @"modelID":version[@"modelID"]});
        }
        [self finish];
    }];
}
- (void)back:(id)sender {
    NSWindow *parent = self.window.sheetParent;
    [self finishThen:^{ ShowRepository(parent, self.document, self.path, self.connection); }];
}
- (void)save:(id)sender { [self finish]; }
@end

static void ShowChangeLists(NSWindow *parent, SSDocument *document, NSString *path, NSDictionary *connection, NSString *branch) {
    SSChangeListSheet *sheet = [[SSChangeListSheet alloc] init];
    sheet.document = document;
    sheet.path = path;
    sheet.branch = branch;
    sheet.connection = connection;
    [sheet present:parent];
}

@interface SSRepositoryLogin : SSEditSheet
@property SSDocument *document;
@property NSTextField *endpoint;
@property NSTextField *username;
@property NSSecureTextField *password;
@property BOOL connecting;
- (void)present:(NSWindow *)parent;
@end

@implementation SSRepositoryLogin
- (void)present:(NSWindow *)parent {
    self.endpoint = Entry(SSString(self.document.repositoryBase, @"endpoint"), @"https://repository.example.com");
    self.username = Entry(nil, @"仓库账号");
    self.password = [[NSSecureTextField alloc] init];
    [self show:parent title:@"连接远程模型仓库" content:Form(@[FormRow(@"服务器", self.endpoint), FormRow(@"用户名", self.username),
        FormRow(@"密码", self.password)]) width:540];
}
- (void)save:(id)sender {
    if (self.connecting) return;
    NSString *endpoint = Trim(self.endpoint.stringValue);
    while ([endpoint hasSuffix:@"/"]) endpoint = [endpoint substringToIndex:endpoint.length-1];
    if (!endpoint.length || !Trim(self.username.stringValue).length || !self.password.stringValue.length) {
        self.message.stringValue = @"请输入服务器地址、用户名和密码。";
        self.message.hidden = NO;
        return;
    }
    NSDictionary *connection = @{@"endpoint":endpoint, @"user":Trim(self.username.stringValue), @"password":self.password.stringValue};
    self.connecting = YES;
    self.endpoint.enabled = self.username.enabled = self.password.enabled = NO;
    RepositoryRequest(connection, @{@"operation":@"catalog"}, nil, ^(NSDictionary *result, NSError *error) {
        if (!self.window.sheetParent) return;
        self.connecting = NO;
        self.endpoint.enabled = self.username.enabled = self.password.enabled = YES;
        if (!result) {
            self.message.stringValue = error.localizedDescription ?: @"无法连接仓库。";
            self.message.hidden = NO;
            return;
        }
        NSWindow *parent = self.window.sheetParent;
        self.password.stringValue = @"";
        [self finishThen:^{ ShowRepository(parent, self.document, nil, connection); }];
    });
}
@end

void SSConnectRepository(NSWindow *parent, SSDocument *document) {
    SSRepositoryLogin *sheet = [[SSRepositoryLogin alloc] init];
    sheet.document = document;
    [sheet present:parent];
}

@interface SSTraceSheet : SSEditSheet
@property NSPopUpButton *from;
@property NSPopUpButton *to;
@property NSPopUpButton *existing;
@property NSTextField *kind;
@property NSTextField *detail;
@property NSDictionary *catalog;
@end

@implementation SSTraceSheet
- (void)discardLink:(id)sender {
    NSString *selected = Choice(self.existing);
    if (!selected.length) return;
    NSString *error = self.commit(@{@"operation":@"deleteTrace", @"id":selected});
    if (error) {
        self.message.stringValue = error;
        self.message.hidden = NO;
    } else [self finish];
}
- (void)save:(id)sender {
    NSString *kind = Trim(self.kind.stringValue);
    NSDictionary *from = self.from.selectedItem.representedObject, *to = self.to.selectedItem.representedObject;
    if (!from || !to || !kind.length) {
        self.message.stringValue = @"请选择起点、终点并填写链接类型。";
        self.message.hidden = NO;
        return;
    }
    NSDictionary *link = @{@"from":from, @"to":to, @"kind":kind, @"detail":Trim(self.detail.stringValue)};
    NSString *error = self.commit(@{@"operation":@"trace", @"trace":link});
    if (error) {
        self.message.stringValue = error;
        self.message.hidden = NO;
    } else [self finish];
}
@end

void SSManageTraces(NSWindow *parent, NSArray<NSDictionary *> *models, NSString *selected, SSCommit commit) {
    NSError *error = nil;
    NSDictionary *catalog = SSRun(@{@"command":@"analysisObjects", @"models":models}, &error);
    if (!catalog) { SSShowError(parent, error); return; }
    NSArray *nodes = SSArray(catalog, @"nodes"), *links = SSArray(catalog, @"links");
    if (!nodes.count && !links.count) { SSShowError(parent, SSError(@"添加模型对象后即可创建追踪链接。")); return; }
    SSTraceSheet *sheet = [[SSTraceSheet alloc] init];
    sheet.commit = commit;
    sheet.catalog = catalog;
    NSString *active = SSString(models.firstObject, @"documentID");
    sheet.from = AnalysisObjects(nodes, active, selected);
    sheet.to = AnalysisObjects(nodes, @"", @"");
    sheet.kind = Entry(@"追踪", @"例如 需求实现");
    sheet.detail = Entry(@"", @"可选");
    NSMutableArray *rows = [NSMutableArray arrayWithArray:@[FormRow(@"起始对象", sheet.from), FormRow(@"目标对象", sheet.to),
        FormRow(@"链接类型", sheet.kind), FormRow(@"备注", sheet.detail)]];
    if (links.count) {
        NSMutableDictionary *names = [NSMutableDictionary dictionary];
        for (NSDictionary *node in nodes) names[node[@"location"]] = SSString(node, @"name");
        NSMutableArray *entries = [NSMutableArray array];
        for (NSDictionary *link in links) {
            NSString *label = [NSString stringWithFormat:@"%@ → %@ · %@", names[link[@"from"]] ?: SSString(link[@"from"], @"objectID"),
                names[link[@"to"]] ?: SSString(link[@"to"], @"objectID"), SSString(link, @"kind")];
            [entries addObject:@[link[@"id"], label]];
        }
        sheet.existing = Choices(entries, @"");
        NSButton *remove = SSButton(@"移除", @"minus.circle", sheet, @selector(discardLink:));
        [rows addObject:FormRow(@"当前模型链接", SSStack(@[sheet.existing, remove], NSUserInterfaceLayoutOrientationHorizontal, 7))];
    }
    [sheet show:parent title:@"管理追踪链接" content:Form(rows) width:640];
}

static NSDictionary<NSString *, NSArray<NSString *> *> *AdvancedClasses(void) {
    return @{
        @"Sequence":@[@"序列", @"Sequences"], @"Synonym":@[@"同义词", @"Synonyms"],
        @"Procedure":@[@"存储过程", @"Procedures"], @"Function":@[@"函数", @"Functions"],
        @"Trigger":@[@"触发器", @"Triggers"], @"User":@[@"用户", @"Users"], @"Role":@[@"角色", @"Roles"],
        @"Group":@[@"组", @"Groups"], @"Permission":@[@"数据库权限", @"Permissions"],
        @"Tablespace":@[@"表空间", @"Tablespaces"], @"DatabasePackage":@[@"数据库包", @"DatabasePackages"],
        @"Partition":@[@"分区", @"Partitions"], @"Fact":@[@"事实", @"Facts"], @"Measure":@[@"度量", @"Measures"],
        @"Dimension":@[@"维度", @"Dimensions"], @"Hierarchy":@[@"层级", @"Hierarchies"],
        @"DimensionHierarchy":@[@"维度层级", @"DimensionHierarchies"], @"Cube":@[@"多维数据集", @"Cubes"],
        @"BusinessRule":@[@"业务规则", @"BusinessRules"],
        @"FactMeasure":@[@"事实度量", @"Measures"], @"FactAttribute":@[@"事实属性", @"Attributes"],
        @"DimensionAttribute":@[@"维度属性", @"Attributes"],
        @"MeasureRestriction":@[@"度量限制条件", @"MeasureRestrictions"],
        @"CubeDimensionAssociation":@[@"Cube 维度关联", @"CubeDimensionAssociations"]
    };
}

NSString *SSAdvancedClassLabel(NSString *kind) {
    return AdvancedClasses()[kind].firstObject ?: kind;
}

static BOOL IsFactMeasure(NSDictionary *object) {
    NSString *class = SSString(object, @"class");
    return [class isEqual:@"FactMeasure"] || ([class isEqual:@"Measure"] && [SSString(object, @"collection") isEqual:@"Measures"]);
}

static NSArray *MeasureOperators(void) {
    return @[@[@"=", @"等于"], @[@"<>", @"不等于"], @[@">", @"大于"], @[@">=", @"大于或等于"],
        @[@"<", @"小于"], @[@"<=", @"小于或等于"], @[@"IN", @"属于成员列表"],
        @[@"IS NULL", @"为空值"], @[@"IS NOT NULL", @"不为空值"]];
}

@interface SSAdvancedSheet : SSEditSheet <NSTokenFieldDelegate, NSTableViewDataSource, NSTableViewDelegate>
@property NSDictionary *original;
@property NSDictionary *model;
@property NSString *definitionKey;
@property NSPopUpButton *kind;
@property NSPopUpButton *parentObject;
@property NSPopUpButton *target;
@property NSPopUpButton *mappingSource;
@property NSPopUpButton *mappingColumn;
@property NSPopUpButton *aggregation;
@property NSPopUpButton *measureType;
@property NSPopUpButton *baseMeasure;
@property NSTextView *measureFormula;
@property NSButton *hiddenMeasure;
@property NSView *standardRows;
@property NSView *formulaRows;
@property NSView *restrictedRows;
@property NSPopUpButton *associationCube;
@property NSPopUpButton *associationDimension;
@property NSPopUpButton *associationFact;
@property NSPopUpButton *associationReference;
@property NSPopUpButton *associationHierarchy;
@property NSTokenField *hierarchyAttributes;
@property NSPopUpButton *restrictionAttribute;
@property NSPopUpButton *restrictionOperator;
@property NSPopUpButton *restrictionMode;
@property NSTextView *restrictionValues;
@property NSTableView *restrictionTable;
@property NSButton *removeRestrictionButton;
@property NSArray<NSDictionary *> *restrictionFields;
@property NSMutableArray<NSMutableDictionary *> *restrictionRows;
@property NSInteger restrictionIndex;
@property NSTextField *name;
@property NSTextField *code;
@property NSTextField *comment;
@property NSTextField *options;
@property NSTextView *definition;
- (void)present:(NSWindow *)parent selected:(NSString *)selected;
@end

@implementation SSAdvancedSheet
- (NSDictionary *)physicalObjectWithID:(NSString *)identifier {
    return SSRow(SSArray(self.model, @"physicalObjects"), identifier);
}
- (NSArray<NSString *> *)sourceIDsForClass:(NSString *)class {
    NSDictionary *parent = [self physicalObjectWithID:SSString(self.original, @"parentID")];
    if ([class isEqual:@"Measure"] || [class isEqual:@"FactMeasure"] || [class isEqual:@"FactAttribute"]) {
        return [SSArray(parent[@"references"], @"SourceTables") valueForKey:@"id"] ?: @[];
    }
    if ([class isEqual:@"DimensionAttribute"]) {
        NSArray *sourceIDs = [SSArray(parent[@"references"], @"SourceTables") valueForKey:@"id"];
        if (sourceIDs.count) return sourceIDs;
        NSString *sourceID = SSArray(self.original[@"references"], @"SourceTable").firstObject[@"id"];
        return sourceID.length ? @[sourceID] : @[];
    }
    return @[];
}
- (NSArray *)columnsForSourceID:(NSString *)sourceID {
    NSDictionary *source = SSRow(SSArray(self.model, @"tables"), sourceID) ?: SSRow(SSArray(self.model, @"views"), sourceID);
    return SSArray(source, @"columns");
}
- (void)loadMappingColumns:(id)sender {
    NSString *sourceID = Choice(self.mappingSource);
    NSArray *columns = [self columnsForSourceID:sourceID];
    NSMutableArray *choices = [NSMutableArray array];
    for (NSDictionary *column in columns) {
        NSString *title = SSString(column, @"name").length ?
            [NSString stringWithFormat:@"%@ · %@", SSString(column, @"code"), SSString(column, @"name")] : SSString(column, @"code");
        [choices addObject:@[column[@"id"], title]];
    }
    NSString *previous = Choice(self.mappingColumn);
    if (!previous.length) previous = SSArray(self.original[@"references"], @"SourceColumns").firstObject[@"id"];
    FillChoices(self.mappingColumn, choices, previous);
}
- (NSArray<NSArray<NSString *> *> *)sourceChoicesForClass:(NSString *)class {
    NSMutableArray *choices = [NSMutableArray array];
    for (NSString *identifier in [self sourceIDsForClass:class]) {
        NSDictionary *source = SSRow(SSArray(self.model, @"tables"), identifier) ?: SSRow(SSArray(self.model, @"views"), identifier);
        if (!source) continue;
        [choices addObject:@[identifier, SSLabel(source)]];
    }
    return choices;
}
- (NSArray<NSArray<NSString *> *> *)choicesForPhysicalClass:(NSString *)class {
    NSMutableArray *choices = [NSMutableArray array];
    for (NSDictionary *object in SSArray(self.model, @"physicalObjects")) {
        if (![SSString(object, @"class") isEqual:class]) continue;
        [choices addObject:@[SSString(object, @"id"), SSGraphName(object)]];
    }
    return choices;
}
- (void)updateMeasureType:(id)sender {
    NSString *type = Choice(self.measureType);
    self.standardRows.hidden = ![type isEqual:@"Standard"];
    self.formulaRows.hidden = ![type isEqual:@"Calculated"];
    self.restrictedRows.hidden = ![type isEqual:@"Restricted"];
}
- (NSArray<NSDictionary *> *)restrictionFieldsForFact:(NSString *)factID {
    NSArray *objects = SSArray(self.model, @"physicalObjects");
    NSMutableArray *fields = [NSMutableArray arrayWithObject:@{@"id":@"", @"role":@"", @"title":@"选择限制属性…"}];
    NSMutableSet *assignedRoles = [NSMutableSet set];
    NSMutableArray *cubes = [NSMutableArray array];
    for (NSDictionary *object in objects) {
        if ([SSString(object, @"class") isEqual:@"FactAttribute"] && [SSString(object, @"parentID") isEqual:factID]) {
            NSString *title = [NSString stringWithFormat:@"事实 · %@ · %@", SSGraphName(object), SSString(object[@"attributes"], @"Code")];
            [fields addObject:@{@"id":object[@"id"], @"role":@"", @"title":title}];
        }
        if ([SSString(object, @"class") isEqual:@"Cube"]) {
            NSArray *roleIDs = [SSArray(object[@"references"], @"Associations") valueForKey:@"id"];
            [assignedRoles addObjectsFromArray:roleIDs];
            if ([SSArray(object[@"references"], @"Fact").firstObject[@"id"] isEqual:factID]) [cubes addObject:object];
        }
    }
    for (NSDictionary *role in objects) {
        if (![SSString(role, @"class") isEqual:@"CubeDimensionAssociation"] ||
            ![SSArray(role[@"references"], @"Object2").firstObject[@"id"] isEqual:factID] || cubes.count == 0) continue;
        NSString *roleID = SSString(role, @"id");
        BOOL available = YES;
        for (NSDictionary *cube in cubes) {
            NSArray *roleIDs = [SSArray(cube[@"references"], @"Associations") valueForKey:@"id"];
            BOOL implicitRole = roleIDs.count == 0 && cubes.count == 1 && ![assignedRoles containsObject:roleID];
            if (!implicitRole && ![roleIDs containsObject:roleID]) { available = NO; break; }
        }
        if (!available) continue;
        NSString *dimensionID = SSArray(role[@"references"], @"Object1").firstObject[@"id"];
        for (NSDictionary *attribute in objects) {
            if (![SSString(attribute, @"class") isEqual:@"DimensionAttribute"] ||
                ![SSString(attribute, @"parentID") isEqual:dimensionID]) continue;
            NSString *title = [NSString stringWithFormat:@"%@ · %@ · %@", SSGraphName(role),
                SSGraphName(attribute), SSString(attribute[@"attributes"], @"Code")];
            [fields addObject:@{@"id":attribute[@"id"], @"role":roleID, @"title":title}];
        }
    }
    return fields;
}
- (NSMutableDictionary *)restrictionDraft:(NSDictionary *)condition {
    NSDictionary *references = condition[@"references"], *attrs = condition[@"attributes"];
    NSString *attributeID = SSArray(references, @"LinkedObject").firstObject[@"id"] ?:
        SSArray(references, @"Attribute").firstObject[@"id"];
    NSString *roleID = SSArray(references, @"Association").firstObject[@"id"] ?: @"";
    NSUInteger fieldIndex = 0, matches = 0;
    for (NSUInteger i = 1; i < self.restrictionFields.count; i++) {
        NSDictionary *field = self.restrictionFields[i];
        if ([field[@"id"] isEqual:attributeID] && (!roleID.length || [roleID isEqual:field[@"role"]])) {
            fieldIndex = i;
            matches++;
        }
    }
    NSString *rawValues = SSString(attrs, @"Values");
    id values = rawValues.length ? [NSJSONSerialization JSONObjectWithData:[rawValues dataUsingEncoding:NSUTF8StringEncoding]
        options:0 error:nil] : nil;
    BOOL valueList = [values isKindOfClass:NSArray.class] && [values count] > 0;
    if (valueList) for (id value in values) if (![value isKindOfClass:NSString.class]) { valueList = NO; break; }
    NSString *op = Trim(SSString(attrs, @"Operator")).uppercaseString;
    if ([op isEqual:@"!="]) op = @"<>";
    if (!op.length) op = valueList && [values count] > 1 ? @"IN" : @"=";
    BOOL excludes = [SSString(attrs, @"Including") isEqual:@"0"] ||
        [SSString(attrs, @"Including").lowercaseString isEqual:@"false"] ||
        [SSString(attrs, @"Mode").lowercaseString isEqual:@"exclude"];
    return [@{@"object":condition ?: @{}, @"field":@(matches == 1 ? fieldIndex : 0).stringValue,
        @"operator":op, @"including":excludes ? @"0" : @"1",
        @"value":valueList ? [values componentsJoinedByString:@"\n"] : SSString(attrs, @"Value")} mutableCopy];
}
- (void)recordRestriction {
    if (self.restrictionIndex < 0 || self.restrictionIndex >= (NSInteger)self.restrictionRows.count) return;
    NSMutableDictionary *row = self.restrictionRows[(NSUInteger)self.restrictionIndex];
    row[@"field"] = Choice(self.restrictionAttribute);
    row[@"operator"] = Choice(self.restrictionOperator);
    row[@"including"] = Choice(self.restrictionMode);
    row[@"value"] = [self.restrictionValues.string copy];
}
- (void)showSelectedRestriction {
    self.restrictionIndex = self.restrictionTable.selectedRow;
    BOOL selected = self.restrictionIndex >= 0;
    NSDictionary *row = selected ? self.restrictionRows[(NSUInteger)self.restrictionIndex] : nil;
    NSArray *operators = MeasureOperators();
    NSString *op = SSString(row, @"operator");
    NSUInteger knownOperator = [operators indexOfObjectPassingTest:^BOOL(NSArray *choice, NSUInteger index, BOOL *stop) {
        return [choice.firstObject isEqual:op];
    }];
    if (op.length && knownOperator == NSNotFound) {
        operators = [operators arrayByAddingObject:@[op, op]];
    }
    FillChoices(self.restrictionOperator, operators, op);
    [self.restrictionAttribute selectItemAtIndex:MAX(0, [SSString(row, @"field") integerValue])];
    [self.restrictionMode selectItemAtIndex:[SSString(row, @"including") isEqual:@"0"] ? 1 : 0];
    self.restrictionAttribute.enabled = self.restrictionOperator.enabled = self.restrictionMode.enabled = selected;
    self.removeRestrictionButton.enabled = selected;
    self.restrictionValues.string = SSString(row, @"value");
    self.restrictionValues.editable = selected && ![op hasPrefix:@"IS "];
}
- (void)restrictionChanged:(id)sender {
    [self recordRestriction];
    NSString *op = Choice(self.restrictionOperator);
    self.restrictionValues.editable = self.restrictionIndex >= 0 && ![op hasPrefix:@"IS "];
    if (self.restrictionIndex >= 0) [self.restrictionTable
        reloadDataForRowIndexes:[NSIndexSet indexSetWithIndex:(NSUInteger)self.restrictionIndex]
        columnIndexes:[NSIndexSet indexSetWithIndexesInRange:NSMakeRange(0, self.restrictionTable.numberOfColumns)]];
}
- (void)tableViewSelectionDidChange:(NSNotification *)notification {
    [self recordRestriction];
    NSInteger previous = self.restrictionIndex;
    [self showSelectedRestriction];
    if (previous >= 0 && previous < (NSInteger)self.restrictionRows.count) {
        [self.restrictionTable reloadDataForRowIndexes:[NSIndexSet indexSetWithIndex:(NSUInteger)previous]
            columnIndexes:[NSIndexSet indexSetWithIndexesInRange:NSMakeRange(0, self.restrictionTable.numberOfColumns)]];
    }
}
- (void)addRestriction:(id)sender {
    [self recordRestriction];
    self.restrictionIndex = -1;
    [self.restrictionRows addObject:[self restrictionDraft:nil]];
    [self.restrictionTable reloadData];
    [self.restrictionTable selectRowIndexes:[NSIndexSet indexSetWithIndex:self.restrictionRows.count - 1] byExtendingSelection:NO];
    [self.restrictionTable scrollRowToVisible:self.restrictionTable.selectedRow];
    [self showSelectedRestriction];
    [self.window makeFirstResponder:self.restrictionAttribute];
}
- (void)removeRestriction:(id)sender {
    if (self.restrictionIndex < 0) return;
    NSInteger removed = self.restrictionIndex;
    self.restrictionIndex = -1;
    [self.restrictionRows removeObjectAtIndex:(NSUInteger)removed];
    [self.restrictionTable reloadData];
    if (self.restrictionRows.count) {
        NSUInteger next = MIN((NSUInteger)removed, self.restrictionRows.count - 1);
        [self.restrictionTable selectRowIndexes:[NSIndexSet indexSetWithIndex:next] byExtendingSelection:NO];
    }
    [self showSelectedRestriction];
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table { return self.restrictionRows.count; }
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)index {
    NSDictionary *row = self.restrictionRows[(NSUInteger)index];
    NSString *op = SSString(row, @"operator");
    NSString *text = @"";
    if ([column.identifier isEqual:@"attribute"]) {
        text = self.restrictionFields[[SSString(row, @"field") integerValue]][@"title"];
    } else if ([column.identifier isEqual:@"operator"]) {
        text = op;
        for (NSArray *choice in MeasureOperators()) if ([choice.firstObject isEqual:op]) text = choice.lastObject;
        if ([SSString(row, @"including") isEqual:@"0"]) text = [@"排除 · " stringByAppendingString:text];
    } else if (![op hasPrefix:@"IS "]) {
        text = [SSString(row, @"value") stringByReplacingOccurrencesOfString:@"\n" withString:@" · "];
    }
    NSTextField *label = SSLabelField(text, 12, NSFontWeightRegular, NSColor.labelColor);
    label.toolTip = text;
    return label;
}
- (NSView *)restrictionEditorForFact:(NSString *)factID {
    self.restrictionFields = [self restrictionFieldsForFact:factID];
    self.restrictionRows = [NSMutableArray array];
    self.restrictionIndex = -1;
    NSString *measureID = SSString(self.original, @"id");
    if (measureID.length) for (NSDictionary *child in SSArray(self.model, @"physicalObjects")) {
        if ([SSString(child, @"class") isEqual:@"MeasureRestriction"] &&
            [SSString(child, @"parentID") isEqual:measureID]) {
            [self.restrictionRows addObject:[self restrictionDraft:child]];
        }
    }
    NSMutableArray *attributes = [NSMutableArray array];
    for (NSUInteger i = 0; i < self.restrictionFields.count; i++) {
        [attributes addObject:@[@(i).stringValue, self.restrictionFields[i][@"title"]]];
    }
    self.restrictionAttribute = Choices(attributes, @"0");
    self.restrictionOperator = Choices(MeasureOperators(), @"=");
    self.restrictionMode = Choices(@[@[@"1", @"包含匹配行"], @[@"0", @"排除匹配行"]], @"1");
    for (NSPopUpButton *popup in @[self.restrictionAttribute, self.restrictionOperator, self.restrictionMode]) {
        popup.target = self;
        popup.action = @selector(restrictionChanged:);
    }
    self.restrictionTable = EditorTable(self, @[@[@"attribute", @"属性", @300], @[@"operator", @"比较", @140],
        @[@"value", @"成员值", @150]], @"度量限制条件");
    self.restrictionTable.rowHeight = 22;
    NSScrollView *list = SSScroll(self.restrictionTable, NO);
    list.borderType = NSBezelBorder;
    [list.heightAnchor constraintEqualToConstant:100].active = YES;
    NSButton *add = SSButton(@"添加条件", @"plus", self, @selector(addRestriction:));
    self.removeRestrictionButton = SSButton(@"移除条件", @"minus", self, @selector(removeRestriction:));
    NSView *buttons = SSStack(@[add, self.removeRestrictionButton, FlexibleSpacer()], NSUserInterfaceLayoutOrientationHorizontal, 6);
    self.restrictionValues = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
    self.restrictionValues.accessibilityLabel = @"限制值";
    self.restrictionValues.automaticQuoteSubstitutionEnabled = NO;
    self.restrictionValues.automaticDashSubstitutionEnabled = NO;
    NSScrollView *values = SSScroll(self.restrictionValues, NO);
    values.borderType = NSBezelBorder;
    [values.heightAnchor constraintEqualToConstant:48].active = YES;
    NSTableView *table = self.restrictionTable;
    [table reloadData];
    if (self.restrictionRows.count) [table selectRowIndexes:[NSIndexSet indexSetWithIndex:0] byExtendingSelection:NO];
    [self showSelectedRestriction];
    return Form(@[FormRow(@"基础度量", self.baseMeasure), list, buttons,
        FormRow(@"限制属性", self.restrictionAttribute), FormRow(@"比较运算", self.restrictionOperator),
        FormRow(@"匹配方式", self.restrictionMode), FormRow(@"值（列表按行）", values)]);
}
- (NSArray *)preparedRestrictions {
    [self recordRestriction];
    NSMutableArray *result = [NSMutableArray array];
    for (NSDictionary *row in self.restrictionRows) {
        NSDictionary *field = self.restrictionFields[[SSString(row, @"field") integerValue]];
        NSString *attributeID = SSString(field, @"id"), *roleID = SSString(field, @"role");
        NSString *op = SSString(row, @"operator");
        if (!attributeID.length || !op.length) return nil;
        NSMutableDictionary *condition = [row[@"object"] mutableCopy];
        NSMutableDictionary *attrs = [condition[@"attributes"] mutableCopy] ?: [NSMutableDictionary dictionary];
        attrs[@"Operator"] = op;
        attrs[@"Including"] = SSString(row, @"including");
        [attrs removeObjectForKey:@"Mode"];
        [attrs removeObjectForKey:@"Values"];
        if ([op hasPrefix:@"IS "]) {
            [attrs removeObjectForKey:@"Value"];
        } else {
            NSString *value = SSString(row, @"value");
            attrs[@"Value"] = value;
            if ([op isEqual:@"IN"]) {
                NSString *lines = [[value stringByReplacingOccurrencesOfString:@"\r\n" withString:@"\n"]
                    stringByReplacingOccurrencesOfString:@"\r" withString:@"\n"];
                NSArray *members = [lines componentsSeparatedByString:@"\n"];
                NSData *json = [NSJSONSerialization dataWithJSONObject:members options:0 error:nil];
                attrs[@"Values"] = [[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding];
            }
        }
        NSMutableDictionary *references = [condition[@"references"] mutableCopy] ?: [NSMutableDictionary dictionary];
        NSString *class = SSString([self physicalObjectWithID:attributeID], @"class");
        references[@"LinkedObject"] = @[@{@"id":attributeID, @"class":class}];
        [references removeObjectForKey:@"Attribute"];
        if (roleID.length) references[@"Association"] = @[@{@"id":roleID, @"class":@"CubeDimensionAssociation"}];
        else [references removeObjectForKey:@"Association"];
        condition[@"class"] = @"MeasureRestriction";
        condition[@"attributes"] = attrs;
        condition[@"references"] = references;
        [result addObject:condition];
    }
    return result;
}
- (NSArray<NSDictionary *> *)dimensionAttributes {
    NSString *dimensionID = Choice(self.parentObject);
    NSMutableArray *attributes = [NSMutableArray array];
    for (NSDictionary *object in SSArray(self.model, @"physicalObjects")) {
        if ([SSString(object, @"class") isEqual:@"DimensionAttribute"] &&
            [SSString(object, @"parentID") isEqual:dimensionID]) {
            [attributes addObject:object];
        }
    }
    return attributes;
}
- (NSArray *)tokenField:(NSTokenField *)tokenField completionsForSubstring:(NSString *)substring
           indexOfToken:(NSInteger)tokenIndex indexOfSelectedItem:(NSInteger *)selectedIndex {
    NSMutableArray *matches = [NSMutableArray array];
    for (NSDictionary *attribute in [self dimensionAttributes]) {
        NSString *code = SSString(attribute[@"attributes"], @"Code");
        NSString *name = SSGraphName(attribute);
        if ([code localizedCaseInsensitiveContainsString:substring] ||
            [name localizedCaseInsensitiveContainsString:substring]) {
            [matches addObject:code];
        }
    }
    return matches;
}
- (id)tokenField:(NSTokenField *)tokenField representedObjectForEditingString:(NSString *)editingString {
    for (NSDictionary *attribute in [self dimensionAttributes]) {
        if ([SSString(attribute, @"id") isEqual:editingString] ||
            [SSString(attribute[@"attributes"], @"Code") localizedCaseInsensitiveCompare:editingString] == NSOrderedSame ||
            [SSGraphName(attribute) localizedCaseInsensitiveCompare:editingString] == NSOrderedSame) {
            return SSString(attribute, @"id");
        }
    }
    return nil;
}
- (NSString *)tokenField:(NSTokenField *)tokenField editingStringForRepresentedObject:(id)object {
    NSDictionary *attribute = [self physicalObjectWithID:[object description]];
    return SSString(attribute[@"attributes"], @"Code");
}
- (NSString *)tokenField:(NSTokenField *)tokenField displayStringForRepresentedObject:(id)object {
    NSDictionary *attribute = [self physicalObjectWithID:[object description]];
    return SSGraphName(attribute);
}
- (NSArray *)tokenField:(NSTokenField *)tokenField shouldAddObjects:(NSArray *)objects atIndex:(NSUInteger)index {
    NSMutableArray *valid = [NSMutableArray array];
    NSMutableSet *seen = [NSMutableSet set];
    for (id value in objects) {
        NSString *identifier = [value isKindOfClass:NSString.class] ? value : @"";
        NSDictionary *attribute = [self physicalObjectWithID:identifier];
        if ([SSString(attribute, @"class") isEqual:@"DimensionAttribute"] &&
            [SSString(attribute, @"parentID") isEqual:Choice(self.parentObject)] &&
            ![seen containsObject:identifier]) {
            [valid addObject:identifier];
            [seen addObject:identifier];
        }
    }
    return valid;
}
- (NSString *)cubeIDForAssociation {
    NSString *associationID = SSString(self.original, @"id");
    for (NSDictionary *object in SSArray(self.model, @"physicalObjects")) {
        if ([SSString(object, @"class") isEqual:@"Cube"] &&
            [[SSArray(object[@"references"], @"Associations") valueForKey:@"id"] containsObject:associationID]) {
            return SSString(object, @"id");
        }
    }
    return @"";
}
- (void)loadAssociationSelections:(id)sender {
    NSString *cubeID = Choice(self.associationCube);
    NSDictionary *cube = [self physicalObjectWithID:cubeID];
    NSString *factID = SSArray(cube[@"references"], @"Fact").firstObject[@"id"];
    NSDictionary *fact = [self physicalObjectWithID:factID];
    FillChoices(self.associationFact, factID.length ? @[@[factID, SSGraphName(fact)]] : @[], factID);
    self.associationFact.enabled = NO;
    NSString *dimensionID = Choice(self.associationDimension);
    NSMutableArray *referenceChoices = [NSMutableArray array];
    NSString *factSourceID = SSArray(fact[@"references"], @"SourceTables").firstObject[@"id"];
    NSDictionary *dimension = [self physicalObjectWithID:dimensionID];
    NSMutableSet *dimensionSources = [NSMutableSet set];
    for (NSDictionary *source in SSArray(dimension[@"references"], @"SourceTables")) {
        if (SSString(source, @"id").length) [dimensionSources addObject:source[@"id"]];
    }
    for (NSDictionary *reference in SSArray(self.model, @"references")) {
        if (![SSString(reference, @"child") isEqual:factSourceID] ||
            ![dimensionSources containsObject:SSString(reference, @"parent")]) continue;
        NSDictionary *child = SSRow(SSArray(self.model, @"tables"), SSString(reference, @"child")) ?:
            SSRow(SSArray(self.model, @"views"), SSString(reference, @"child"));
        NSDictionary *parent = SSRow(SSArray(self.model, @"tables"), SSString(reference, @"parent")) ?:
            SSRow(SSArray(self.model, @"views"), SSString(reference, @"parent"));
        NSString *title = [NSString stringWithFormat:@"%@ → %@ · %@", SSLabel(child), SSLabel(parent), SSString(reference, @"code")];
        [referenceChoices addObject:@[SSString(reference, @"id"), title]];
    }
    NSString *referenceID = Choice(self.associationReference);
    if (!referenceID.length) referenceID = SSArray(self.original[@"references"], @"SourceReference").firstObject[@"id"];
    FillChoices(self.associationReference, referenceChoices, referenceID);
    NSMutableArray *hierarchyChoices = [NSMutableArray array];
    for (NSDictionary *object in SSArray(self.model, @"physicalObjects")) {
        if (![SSString(object, @"class") isEqual:@"DimensionHierarchy"] ||
            ![SSString(object, @"parentID") isEqual:dimensionID]) continue;
        [hierarchyChoices addObject:@[SSString(object, @"id"), SSGraphName(object)]];
    }
    NSString *hierarchyID = Choice(self.associationHierarchy);
    if (!hierarchyID.length) hierarchyID = SSArray(self.original[@"references"], @"Hierarchy").firstObject[@"id"];
    FillChoices(self.associationHierarchy, hierarchyChoices, hierarchyID);
}
- (NSArray<NSView *> *)warehouseMappingRowsForClass:(NSString *)class attributes:(NSDictionary *)attrs references:(NSDictionary *)references {
    NSMutableArray<NSView *> *rows = [NSMutableArray array];
    BOOL measure = IsFactMeasure(self.original);
    if (measure || [class isEqual:@"FactAttribute"] || [class isEqual:@"DimensionAttribute"]) {
        NSArray *sourceChoices = [self sourceChoicesForClass:class];
        NSString *sourceID = SSArray(references, @"SourceTable").firstObject[@"id"];
        self.mappingSource = Choices(sourceChoices, sourceID);
        self.mappingSource.target = self;
        self.mappingSource.action = @selector(loadMappingColumns:);
        self.mappingColumn = Choices(@[], @"");
        [self loadMappingColumns:nil];
        NSArray *mapping = @[FormRow(@"来源表", self.mappingSource), FormRow(@"来源字段", self.mappingColumn)];
        if (!measure) return mapping;

        NSString *type = SSString(attrs, @"Type").length ? SSString(attrs, @"Type") : SSString(attrs, @"MeasureType");
        if (!type.length) {
            if (SSArray(references, @"BaseMeasure").count) type = @"Restricted";
            else if (SSString(attrs, @"FormulaExpression").length) type = @"Calculated";
            else type = @"Standard";
        }
        NSArray *types = @[@[@"Standard", @"标准"], @[@"Calculated", @"计算"], @[@"Restricted", @"受限"]];
        self.measureType = Choices(types, Trim(type).capitalizedString);
        self.measureType.target = self;
        self.measureType.action = @selector(updateMeasureType:);
        NSString *aggregation = Trim(SSString(attrs, @"AggregateFunction")).uppercaseString;
        if ([aggregation isEqual:@"AVERAGE"]) aggregation = @"AVG";
        self.aggregation = Choices(@[@[@"SUM", @"求和"], @[@"AVG", @"平均"], @[@"MIN", @"最小值"],
            @[@"MAX", @"最大值"], @[@"COUNT", @"计数"]], aggregation);
        self.hiddenMeasure = [NSButton checkboxWithTitle:@"对业务用户隐藏" target:nil action:nil];
        self.hiddenMeasure.state = [SSString(attrs, @"Hidden") boolValue] ? NSControlStateValueOn : NSControlStateValueOff;
        self.measureFormula = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
        self.measureFormula.editable = YES;
        self.measureFormula.automaticQuoteSubstitutionEnabled = NO;
        self.measureFormula.automaticDashSubstitutionEnabled = NO;
        self.measureFormula.accessibilityLabel = @"公式表达式";
        self.measureFormula.string = SSString(attrs, @"FormulaExpression");
        NSScrollView *formulaScroll = SSScroll(self.measureFormula, NO);
        formulaScroll.borderType = NSBezelBorder;
        [formulaScroll.heightAnchor constraintEqualToConstant:76].active = YES;
        self.formulaRows = Form(@[FormRow(@"公式表达式", formulaScroll), FormRow(@"字段标识",
            SSLabelField(@"用当前事实中的标识写公式，例如 quantity * unit_price", 12, NSFontWeightRegular, NSColor.secondaryLabelColor))]);
        NSString *factID = SSString(self.original, @"parentID");
        NSMutableArray *baseChoices = [NSMutableArray arrayWithObject:@[@"", @"选择基础度量…"]];
        for (NSDictionary *candidate in SSArray(self.model, @"physicalObjects")) {
            if (IsFactMeasure(candidate) && [SSString(candidate, @"parentID") isEqual:factID] &&
                ![SSString(candidate, @"id") isEqual:SSString(self.original, @"id")]) {
                NSString *label = [NSString stringWithFormat:@"%@ · %@", SSGraphName(candidate), SSString(candidate[@"attributes"], @"Code")];
                [baseChoices addObject:@[SSString(candidate, @"id"), label]];
            }
        }
        self.baseMeasure = Choices(baseChoices, SSArray(references, @"BaseMeasure").firstObject[@"id"]);
        self.standardRows = Form(mapping);
        self.restrictedRows = [self restrictionEditorForFact:factID];
        [rows addObjectsFromArray:@[FormRow(@"度量类型", self.measureType), FormRow(@"聚合函数", self.aggregation),
            FormRow(@"可见性", self.hiddenMeasure), self.standardRows, self.formulaRows, self.restrictedRows]];
    } else if ([class isEqual:@"DimensionHierarchy"]) {
        self.hierarchyAttributes = [[NSTokenField alloc] initWithFrame:NSZeroRect];
        self.hierarchyAttributes.delegate = self;
        self.hierarchyAttributes.tokenStyle = NSTokenStyleRounded;
        self.hierarchyAttributes.tokenizingCharacterSet = [NSCharacterSet characterSetWithCharactersInString:@",;"];
        self.hierarchyAttributes.placeholderString = @"输入维度属性标识并按回车";
        self.hierarchyAttributes.objectValue = [SSArray(references, @"Attributes") valueForKey:@"id"] ?: @[];
        [rows addObject:FormRow(@"层级属性", self.hierarchyAttributes)];
    } else if ([class isEqual:@"CubeDimensionAssociation"]) {
        NSString *cubeID = SSArray(self.original[@"references"], @"Cube").firstObject[@"id"];
        if (!cubeID.length) cubeID = [self cubeIDForAssociation];
        self.associationCube = Choices([self choicesForPhysicalClass:@"Cube"], cubeID);
        self.associationCube.target = self;
        self.associationCube.action = @selector(loadAssociationSelections:);
        self.associationDimension = Choices([self choicesForPhysicalClass:@"Dimension"],
            SSArray(references, @"Object1").firstObject[@"id"]);
        self.associationDimension.target = self;
        self.associationDimension.action = @selector(loadAssociationSelections:);
        self.associationFact = Choices(@[], @"");
        self.associationReference = Choices(@[], @"");
        self.associationHierarchy = Choices(@[], @"");
        [self loadAssociationSelections:nil];
        [rows addObject:FormRow(@"多维数据集", self.associationCube)];
        [rows addObject:FormRow(@"关联维度", self.associationDimension)];
        [rows addObject:FormRow(@"关联事实", self.associationFact)];
        [rows addObject:FormRow(@"来源外键", self.associationReference)];
        [rows addObject:FormRow(@"维度层级", self.associationHierarchy)];
    }
    return rows;
}
- (void)updateKind:(id)sender {
    NSString *class = Choice(self.kind);
    self.target.enabled = [class isEqual:@"Synonym"];
    if (!self.original.count && [class isEqual:@"Trigger"] && !self.definition.string.length) {
        NSString *dialect = SSString(self.model, @"dialect");
        if ([dialect isEqual:@"sqlite"]) self.definition.string = @"CREATE TRIGGER %TRIGGER% AFTER INSERT ON %TABLE%\nBEGIN\n    SELECT 1;\nEND;";
    }
}
- (void)present:(NSWindow *)parent selected:(NSString *)selected {
    NSDictionary<NSString *, NSArray<NSString *> *> *classes = AdvancedClasses();
    NSDictionary *attrs = self.original[@"attributes"];
    NSString *class = SSString(self.original, @"class");
    NSMutableArray *types = [NSMutableArray array];
    if (class.length) [types addObject:@[class, SSAdvancedClassLabel(class)]];
    else for (NSString *kind in [classes.allKeys sortedArrayUsingSelector:@selector(compare:)]) {
        if ([@[@"Measure", @"FactMeasure", @"MeasureRestriction"] containsObject:kind]) continue;
        [types addObject:@[kind, classes[kind].firstObject]];
    }
    self.kind = Choices(types, class.length ? class : @"Sequence");
    self.kind.target = self;
    self.kind.action = @selector(updateKind:);
    self.name = Entry(SSString(attrs, @"Name"), @"");
    self.code = Entry(SSString(attrs, @"Code"), @"");
    self.comment = Entry(SSString(attrs, @"Comment"), @"");
    self.options = Entry(SSString(attrs, @"PhysicalOptions"), @"例如 START WITH 100 INCREMENT BY 5");
    self.definitionKey = @{@"Procedure":@"Procedure.Text", @"Function":@"Procedure.Text", @"Trigger":@"Trigger.Text"}[class] ?: @"SQLDefinition";
    for (NSString *key in @[@"Procedure.Text", @"Trigger.Text", @"Trigger.Script", @"SQLDefinition", @"Definition"]) {
        if (SSString(attrs, key).length) { self.definitionKey = key; break; }
    }
    NSMutableArray *parents = [NSMutableArray arrayWithObject:@[@"", @"模型根目录"]];
    NSMutableArray *targets = [NSMutableArray arrayWithObject:@[@"", @"无"]];
    for (NSString *collection in @[@"tables", @"views", @"packages", @"physicalObjects"]) {
        for (NSDictionary *object in SSArray(self.model, collection)) {
            NSString *identifier = SSString(object, @"id");
            if ([identifier isEqual:SSString(self.original, @"id")] || [SSString(object, @"class") hasSuffix:@"Symbol"]) continue;
            NSString *label = [collection isEqual:@"physicalObjects"] ? SSGraphName(object) : SSLabel(object);
            [parents addObject:@[identifier, label]];
            if ([collection isEqual:@"tables"] || [collection isEqual:@"views"]) [targets addObject:@[identifier, label]];
        }
    }
    self.parentObject = Choices(parents, self.original.count ? SSString(self.original, @"parentID") : selected);
    self.target = Choices(targets, SSString(SSArray(self.original[@"references"], @"TargetObject").firstObject, @"id"));
    self.definition = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
    self.definition.string = SSString(attrs, self.definitionKey);
    self.definition.editable = YES;
    self.definition.automaticQuoteSubstitutionEnabled = NO;
    NSScrollView *scroll = SSScroll(self.definition, NO);
    scroll.borderType = NSBezelBorder;
    [scroll.heightAnchor constraintEqualToConstant:150].active = YES;
    [self updateKind:nil];
    NSMutableArray *controls = [NSMutableArray arrayWithArray:@[FormRow(@"显示名", self.name), FormRow(@"标识", self.code)]];
    BOOL measure = IsFactMeasure(self.original);
    if (measure) {
        self.parentObject.enabled = NO;
        [controls insertObject:FormRow(@"所属事实", self.parentObject) atIndex:0];
    } else {
        [controls insertObject:FormRow(@"所属对象", self.parentObject) atIndex:0];
        [controls insertObject:FormRow(@"类型", self.kind) atIndex:0];
        [controls addObjectsFromArray:@[FormRow(@"同义词目标", self.target), FormRow(@"存储选项", self.options), FormRow(@"SQL 定义", scroll)]];
    }
    [controls addObject:FormRow(@"备注", self.comment)];
    [controls addObjectsFromArray:[self warehouseMappingRowsForClass:class attributes:attrs references:self.original[@"references"] ?: @{}]];
    BOOL editing = SSString(self.original, @"id").length > 0;
    NSStackView *form = Form(controls);
    if (measure) [self updateMeasureType:nil];
    NSString *title = measure ? (editing ? @"编辑事实度量" : @"新建事实度量") : (editing ? @"编辑物理对象" : @"新建物理对象");
    [self show:parent title:title content:form width:710];
}
- (void)save:(id)sender {
    [self.window makeFirstResponder:nil];
    NSString *class = Choice(self.kind), *code = Trim(self.code.stringValue), *name = Trim(self.name.stringValue);
    if (!code.length) code = name;
    if (!code.length) { self.message.stringValue = @"请输入对象标识。"; self.message.hidden = NO; return; }
    NSString *parent = Choice(self.parentObject), *target = Choice(self.target);
    if ([class isEqual:@"Trigger"] && !SSRow(SSArray(self.model, @"tables"), parent) && !SSRow(SSArray(self.model, @"views"), parent)) {
        self.message.stringValue = @"触发器需要选择所属的表或视图。";
        self.message.hidden = NO;
        return;
    }
    NSMutableDictionary *object = [self.original mutableCopy];
    NSMutableDictionary *attrs = [object[@"attributes"] mutableCopy] ?: [NSMutableDictionary dictionary];
    attrs[@"Name"] = name.length ? name : code;
    attrs[@"Code"] = code;
    attrs[@"Comment"] = self.comment.stringValue;
    if (!IsFactMeasure(self.original)) {
        attrs[@"PhysicalOptions"] = Trim(self.options.stringValue);
        NSString *key = self.original.count ? self.definitionKey : @{@"Procedure":@"Procedure.Text", @"Function":@"Procedure.Text", @"Trigger":@"Trigger.Text"}[class];
        attrs[key ?: @"SQLDefinition"] = Trim(self.definition.string);
    }
    NSMutableDictionary *references = [object[@"references"] mutableCopy] ?: [NSMutableDictionary dictionary];
    if ([class isEqual:@"Synonym"]) {
        if (target.length) references[@"TargetObject"] = @[@{@"id":target, @"class":SSRow(SSArray(self.model, @"views"), target) ? @"View" : @"Table"}];
        else [references removeObjectForKey:@"TargetObject"];
    }
    BOOL measure = IsFactMeasure(self.original);
    NSString *type = Choice(self.measureType);
    if ((measure && [type isEqual:@"Standard"]) || [class isEqual:@"FactAttribute"] || [class isEqual:@"DimensionAttribute"]) {
        NSString *sourceID = Choice(self.mappingSource), *columnID = Choice(self.mappingColumn);
        NSDictionary *source = SSRow(SSArray(self.model, @"tables"), sourceID) ?: SSRow(SSArray(self.model, @"views"), sourceID);
        NSDictionary *column = SSRow(SSArray(source, @"columns"), columnID);
        if (!source || !column) {
            self.message.stringValue = @"请选择有效的来源表和字段。";
            self.message.hidden = NO;
            return;
        }
        NSString *sourceClass = SSRow(SSArray(self.model, @"tables"), sourceID) ? @"Table" : @"View";
        references[@"SourceTable"] = @[@{@"id":sourceID, @"class":sourceClass}];
        references[@"SourceColumns"] = @[@{@"id":columnID, @"class":[sourceClass isEqual:@"Table"] ? @"Column" : @"ViewColumn"}];
        NSString *type = SSString(column, @"type");
        if (type.length) attrs[@"DataType"] = type;
        else [attrs removeObjectForKey:@"DataType"];
    }
    if (measure) {
        attrs[@"Type"] = type;
        attrs[@"AggregateFunction"] = Choice(self.aggregation);
        attrs[@"Hidden"] = self.hiddenMeasure.state == NSControlStateValueOn ? @"1" : @"0";
        [attrs removeObjectForKey:@"MeasureType"];
        [attrs removeObjectForKey:@"Formula"];
        [attrs removeObjectForKey:@"FormulaExpression"];
        [references removeObjectForKey:@"BaseMeasure"];
        if (![type isEqual:@"Standard"]) {
            [references removeObjectForKey:@"SourceTable"];
            [references removeObjectForKey:@"SourceColumns"];
        }
        NSArray *conditions = @[];
        if ([type isEqual:@"Calculated"]) {
            attrs[@"Formula"] = @"1";
            attrs[@"FormulaExpression"] = Trim(self.measureFormula.string);
        } else if ([type isEqual:@"Restricted"]) {
            NSString *baseID = Choice(self.baseMeasure);
            if (!baseID.length) {
                self.message.stringValue = @"请选择基础度量。";
                self.message.hidden = NO;
                return;
            }
            conditions = [self preparedRestrictions];
            if (!conditions.count) {
                self.message.stringValue = @"请添加限制条件并为每条条件选择属性。";
                self.message.hidden = NO;
                return;
            }
            references[@"BaseMeasure"] = @[@{@"id":baseID, @"class":SSString([self physicalObjectWithID:baseID], @"class")}];
        }
        object[@"measureRestrictions"] = conditions;
    }
    if ([class isEqual:@"CubeDimensionAssociation"]) {
        NSString *cubeID = Choice(self.associationCube);
        NSString *dimensionID = Choice(self.associationDimension), *factID = Choice(self.associationFact);
        NSString *referenceID = Choice(self.associationReference), *hierarchyID = Choice(self.associationHierarchy);
        if (!cubeID.length || !dimensionID.length || !factID.length || !referenceID.length || !hierarchyID.length) {
            self.message.stringValue = @"请选择多维数据集、维度、来源外键和层级。";
            self.message.hidden = NO;
            return;
        }
        references[@"Object1"] = @[@{@"id":dimensionID, @"class":@"Dimension"}];
        references[@"Object2"] = @[@{@"id":factID, @"class":@"Fact"}];
        references[@"SourceReference"] = @[@{@"id":referenceID, @"class":@"Reference"}];
        references[@"Hierarchy"] = @[@{@"id":hierarchyID, @"class":@"DimensionHierarchy"}];
        object[@"cubeID"] = cubeID;
        if (!self.original.count) object[@"parentID"] = @"";
    }
    if ([class isEqual:@"DimensionHierarchy"]) {
        id value = self.hierarchyAttributes.objectValue;
        NSArray *identifiers = [value isKindOfClass:NSArray.class] ? value : @[];
        NSMutableArray *members = [NSMutableArray array];
        for (NSString *identifier in identifiers) {
            if (identifier.length) [members addObject:@{@"id":identifier, @"class":@"DimensionAttribute"}];
        }
        references[@"Attributes"] = members;
    }
    object[@"id"] = object[@"id"] ?: NSUUID.UUID.UUIDString;
    object[@"class"] = class;
    object[@"parentID"] = parent;
    object[@"collection"] = object[@"collection"] ?: AdvancedClasses()[class].lastObject;
    object[@"attributes"] = attrs;
    object[@"references"] = references;
    NSString *error = self.commit(object);
    if (error) { self.message.stringValue = error; self.message.hidden = NO; }
    else [self finish];
}
@end

void SSEditAdvancedObject(NSWindow *parent, NSDictionary *model, NSDictionary *object, NSString *selected, SSCommit commit) {
    SSAdvancedSheet *sheet = [[SSAdvancedSheet alloc] init];
    sheet.model = model;
    sheet.original = object ?: @{};
    sheet.commit = commit;
    [sheet present:parent selected:selected];
}

void SSCreateFactMeasure(NSWindow *parent, NSDictionary *model, NSString *factID, SSCommit commit) {
    NSDictionary *measure = @{@"class":@"FactMeasure", @"collection":@"Measures", @"parentID":factID,
        @"attributes":@{@"Type":@"Standard", @"AggregateFunction":@"SUM"}};
    SSEditAdvancedObject(parent, model, measure, factID, commit);
}

void SSCreateCubeDimensionAssociation(NSWindow *parent, NSDictionary *model, SSCommit commit) {
    SSAdvancedSheet *sheet = [[SSAdvancedSheet alloc] init];
    sheet.model = model;
    sheet.original = @{@"class":@"CubeDimensionAssociation", @"attributes":@{}, @"references":@{}};
    sheet.commit = commit;
    [sheet present:parent selected:@""];
}

void SSCreateDimensionHierarchy(NSWindow *parent, NSDictionary *model, NSString *dimensionID, SSCommit commit) {
    SSAdvancedSheet *sheet = [[SSAdvancedSheet alloc] init];
    sheet.model = model;
    sheet.original = @{
        @"class":@"DimensionHierarchy",
        @"parentID":dimensionID ?: @"",
        @"collection":@"DimensionHierarchies",
        @"attributes":@{@"Name":@"新维度层级", @"Code":@"new_hierarchy"},
        @"references":@{@"Attributes":@[]}
    };
    sheet.commit = commit;
    [sheet present:parent selected:dimensionID ?: @""];
}

@interface SSDBMSSheet : SSEditSheet
@property NSDictionary *items;
@property NSPopUpButton *entries;
@property NSTextView *value;
@property NSTextField *comment;
@end

@implementation SSDBMSSheet
- (void)selectEntry:(id)sender {
    NSDictionary *item = self.items[Choice(self.entries)];
    self.value.string = SSString(item, @"value");
    self.comment.stringValue = SSString(item, @"comment");
    self.comment.toolTip = self.comment.stringValue;
}
- (void)save:(id)sender {
    NSString *identifier = Choice(self.entries);
    if (!identifier.length) return;
    NSString *error = self.commit(@{@"id":identifier, @"value":self.value.string});
    if (error) { self.message.stringValue = error; self.message.hidden = NO; }
    else [self finish];
}
@end

void SSEditDBMS(NSWindow *parent, NSDictionary *dbms, SSCommit commit) {
    SSDBMSSheet *sheet = [[SSDBMSSheet alloc] init];
    sheet.commit = commit;
    sheet.items = dbms[@"items"];
    NSMutableArray *entries = [NSMutableArray array];
    for (NSString *path in [sheet.items.allKeys sortedArrayUsingSelector:@selector(compare:)]) [entries addObject:@[path,path]];
    sheet.entries = Choices(entries, @"Script/Objects/Table/Create");
    sheet.entries.lineBreakMode = NSLineBreakByTruncatingTail;
    sheet.entries.target = sheet;
    sheet.entries.action = @selector(selectEntry:);
    sheet.value = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
    sheet.value.editable = YES;
    sheet.value.automaticQuoteSubstitutionEnabled = NO;
    sheet.comment = SSLabelField(@"", 11, NSFontWeightRegular, NSColor.secondaryLabelColor);
    NSScrollView *scroll = SSScroll(sheet.value, YES);
    [scroll.heightAnchor constraintEqualToConstant:258].active = YES;
    [sheet selectEntry:nil];
    [sheet show:parent title:SSString(dbms, @"name") content:Form(@[
        FormRow(@"XDB 条目", sheet.entries), sheet.comment, scroll]) width:740];
}

@interface SSJDBCSheet : SSEditSheet <NSTableViewDataSource, NSTableViewDelegate>
@property NSTextField *address;
@property NSTextField *username;
@property NSSecureTextField *password;
@property NSTextField *scope;
@property NSTextField *java;
@property NSTextField *drivers;
@property NSTextView *query;
@property NSTextField *status;
@property NSTableView *grid;
@property NSArray *rows;
@property NSArray<NSButton *> *actions;
@property NSDictionary *model;
- (void)present:(NSWindow *)parent;
@end

@implementation SSJDBCSheet
- (void)pickDrivers:(id)sender {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:@"jar"] ?: UTTypeData];
    panel.allowsMultipleSelection = YES;
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse result) {
        if (result == NSModalResponseOK) self.drivers.stringValue = [[panel.URLs valueForKey:@"path"] componentsJoinedByString:@":"];
    }];
}
- (void)pickJava:(id)sender {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse result) {
        if (result == NSModalResponseOK) self.java.stringValue = panel.URL.path;
    }];
}
- (void)run:(NSButton *)sender {
    NSString *command = sender.identifier;
    if (!Trim(self.address.stringValue).length) {
        self.status.stringValue = @"请输入 JDBC 连接地址。";
        return;
    }
    NSMutableArray *jars = [NSMutableArray array];
    for (NSString *jar in [self.drivers.stringValue componentsSeparatedByString:@":"]) {
        if (Trim(jar).length) [jars addObject:Trim(jar)];
    }
    NSDictionary *options = @{@"url":Trim(self.address.stringValue), @"user":self.username.stringValue, @"password":self.password.stringValue,
        @"scope":Trim(self.scope.stringValue), @"java":Trim(self.java.stringValue), @"jars":jars};
    NSDictionary *request = @{@"command":command, @"jdbc":options, @"value":self.query.string};
    for (NSButton *button in self.actions) button.enabled = NO;
    self.status.stringValue = @"正在连接…";
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        NSError *error = nil;
        NSDictionary *result = SSRun(request, &error);
        dispatch_async(dispatch_get_main_queue(), ^{
            if (!self.window) return;
            for (NSButton *button in self.actions) button.enabled = YES;
            if (!result) {
                self.status.stringValue = error.localizedDescription;
                self.status.toolTip = error.localizedDescription;
                return;
            }
            if ([command isEqual:@"reverseJDBC"]) {
                NSDictionary *model = result[@"model"];
                [self finish];
                [(id<SSModelPresenter>)NSApp.delegate presentModel:model];
                return;
            }
            if ([command isEqual:@"executeJDBC"]) {
                self.status.stringValue = [NSString stringWithFormat:@"执行完成 · %@ 行受影响", result[@"affected"]];
                return;
            }
            NSDictionary *query = result[@"query"];
            for (NSTableColumn *column in self.grid.tableColumns.copy) [self.grid removeTableColumn:column];
            NSUInteger index = 0;
            for (NSString *title in SSArray(query, @"headers")) {
                NSTableColumn *column = [[NSTableColumn alloc] initWithIdentifier:[@(index++) stringValue]];
                column.title = title;
                column.width = 134;
                [self.grid addTableColumn:column];
            }
            self.rows = SSArray(query, @"rows");
            [self.grid reloadData];
            self.status.stringValue = [NSString stringWithFormat:@"%lu 行%@", (unsigned long)self.rows.count,
                [query[@"truncated"] boolValue] ? @"（已截取前 1000 行）" : @""];
        });
    });
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table { return self.rows.count; }
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    id value = self.rows[row][column.identifier.integerValue];
    NSTextField *label = SSLabelField(value == NSNull.null ? @"NULL" : [value description], 12, NSFontWeightRegular, NSColor.labelColor);
    label.selectable = YES;
    return label;
}
- (void)fillSQL:(id)sender {
    NSError *error = nil;
    NSDictionary *result = SSRun(@{@"command":@"sql", @"model":self.model}, &error);
    if (result) self.query.string = SSString(result, @"text");
    else self.status.stringValue = error.localizedDescription;
}
- (void)save:(id)sender { [self finish]; }
- (void)present:(NSWindow *)parent {
    self.address = Entry(@"", @"jdbc:mysql://localhost:3306/database");
    self.username = Entry(@"", @"用户名");
    self.password = [[NSSecureTextField alloc] init];
    self.password.placeholderString = @"密码";
    [self.password setContentHuggingPriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
    self.scope = Entry(@"", @"可留空");
    self.java = Entry(@"", @"系统 java（JDK 17 或更新）");
    self.drivers = Entry(@"", @"选择数据库驱动及其依赖 JAR");
    self.query = TextArea([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular]);
    self.query.editable = YES;
    self.query.automaticQuoteSubstitutionEnabled = NO;
    NSScrollView *editor = SSScroll(self.query, NO);
    [editor.heightAnchor constraintEqualToConstant:105].active = YES;
    self.grid = EditorTable(self, @[], @"JDBC 查询结果");
    self.grid.columnAutoresizingStyle = NSTableViewNoColumnAutoresizing;
    NSScrollView *grid = SSScroll(self.grid, YES);
    [grid.heightAnchor constraintEqualToConstant:124].active = YES;
    self.status = SSLabelField(@"", 12, NSFontWeightRegular, NSColor.secondaryLabelColor);
    NSButton *reverse = SSButton(@"逆向为 PDM", @"arrow.down.doc", self, @selector(run:));
    NSButton *query = SSButton(@"查询", @"play", self, @selector(run:));
    NSButton *execute = SSButton(@"执行 SQL", @"terminal", self, @selector(run:));
    reverse.identifier = @"reverseJDBC";
    query.identifier = @"queryJDBC";
    execute.identifier = @"executeJDBC";
    self.actions = @[reverse, query, execute];
    NSMutableArray *actions = [NSMutableArray arrayWithArray:self.actions];
    if (self.model) [actions addObject:SSButton(@"填入模型 DDL", nil, self, @selector(fillSQL:))];
    NSView *account = SSStack(@[self.username, self.password], NSUserInterfaceLayoutOrientationHorizontal, 8);
    NSView *java = SSStack(@[self.java, SSButton(@"选择…", nil, self, @selector(pickJava:))], NSUserInterfaceLayoutOrientationHorizontal, 7);
    NSView *drivers = SSStack(@[self.drivers, SSButton(@"选择…", nil, self, @selector(pickDrivers:))], NSUserInterfaceLayoutOrientationHorizontal, 7);
    [self show:parent title:@"连接 JDBC 数据库" content:Form(@[
        FormRow(@"连接地址", self.address), FormRow(@"身份", account), FormRow(@"Schema / 库", self.scope),
        FormRow(@"JDBC 驱动", drivers), FormRow(@"Java", java),
        FormRow(@"SQL", editor), SSStack(actions, NSUserInterfaceLayoutOrientationHorizontal, 8),
        self.status, grid]) width:744];
}
@end

void SSOpenJDBC(NSWindow *parent, NSDictionary *model) {
    SSJDBCSheet *sheet = [[SSJDBCSheet alloc] init];
    sheet.model = model;
    [sheet present:parent];
}

@interface SSGlossarySheet : SSEditSheet <NSTableViewDataSource, NSTableViewDelegate>
@property SSDocument *document;
@property NSTextField *glossaryName;
@property NSSearchField *search;
@property NSTableView *table;
@property NSMutableArray<NSDictionary *> *terms;
@property NSArray<NSNumber *> *visible;
@property NSDictionary<NSString *, NSTextField *> *inputs;
@property NSButton *removeButton;
@property NSInteger selectedIndex;
- (void)present:(NSWindow *)parent;
@end

@implementation SSGlossarySheet
- (void)present:(NSWindow *)parent {
    NSDictionary *glossary = self.document.model[@"glossary"];
    self.glossaryName = Entry(glossary ? SSString(glossary, @"name") : @"企业术语表", @"术语表名称");
    self.terms = [SSArray(glossary, @"terms") mutableCopy];
    self.selectedIndex = -1;
    self.search = [[NSSearchField alloc] init];
    self.search.placeholderString = @"输入术语、标识或同义词";
    self.search.sendsSearchStringImmediately = YES;
    self.search.target = self;
    self.search.action = @selector(filter:);
    self.table = EditorTable(self, @[@[@"name", @"标准术语", @180], @[@"code", @"标识", @125],
        @[@"category", @"分类", @115], @[@"synonyms", @"同义词", @240]], @"企业术语");
    NSScrollView *scroll = SSScroll(self.table, YES);
    [scroll.heightAnchor constraintEqualToConstant:175].active = YES;
    NSMutableDictionary *fields = [NSMutableDictionary dictionary];
    for (NSArray *entry in @[@[@"name", @"标准术语"], @[@"code", @"标识"], @[@"category", @"分类"], @[@"synonyms", @"同义词"],
        @[@"description", @"描述"], @[@"related", @"相关术语"], @[@"url", @"参考 URL"]]) {
        fields[entry[0]] = Entry(nil, entry[1]);
        [fields[entry[0]] setAccessibilityLabel:entry[1]];
    }
    self.inputs = fields;
    NSButton *clear = SSButton(@"新术语", @"plus", self, @selector(clearTerm:));
    NSButton *update = SSButton(@"添加或更新", @"checkmark", self, @selector(updateTerm:));
    self.removeButton = SSButton(@"移除术语", @"minus", self, @selector(removeTerm:));
    NSButton *import = SSButton(@"导入…", @"arrow.down.doc", self, @selector(importTerms:));
    NSButton *extract = SSButton(@"提取模型对象名称", nil, self, @selector(extractTerms:));
    NSButton *export = SSButton(@"导出 JSON…", @"square.and.arrow.up", self, @selector(exportTerms:));
    [self show:parent title:@"企业术语表" content:Form(@[
        FormRow(@"名称", self.glossaryName), FormRow(@"名称建议", self.search), scroll,
        SSStack(@[fields[@"name"], fields[@"code"], fields[@"category"]], NSUserInterfaceLayoutOrientationHorizontal, 8),
        SSStack(@[fields[@"synonyms"], fields[@"related"]], NSUserInterfaceLayoutOrientationHorizontal, 8),
        SSStack(@[fields[@"description"], fields[@"url"]], NSUserInterfaceLayoutOrientationHorizontal, 8),
        SSStack(@[clear, update, self.removeButton, FlexibleSpacer(), import, extract, export], NSUserInterfaceLayoutOrientationHorizontal, 7),
    ]) width:770];
    [self filter:nil];
    self.removeButton.enabled = NO;
}
- (void)showErrorText:(NSString *)message {
    self.message.stringValue = message ?: @"术语表操作失败。";
    self.message.hidden = NO;
}
- (NSDictionary *)glossary {
    return @{@"name":Trim(self.glossaryName.stringValue), @"terms":self.terms};
}
- (NSString *)valueForEntry:(NSDictionary *)entry key:(NSString *)key {
    if ([@[@"synonyms", @"related"] containsObject:key]) return [SSArray(entry, key) componentsJoinedByString:@"，"];
    return SSString(entry, key);
}
- (void)filter:(id)sender {
    NSString *query = Trim(self.search.stringValue);
    NSMutableArray *indexes = [NSMutableArray array];
    for (NSUInteger i = 0; i < self.terms.count; i++) {
        NSDictionary *term = self.terms[i];
        for (NSString *key in @[@"name", @"code", @"category", @"synonyms"]) {
            if (!query.length || [[self valueForEntry:term key:key] localizedCaseInsensitiveContainsString:query]) {
                [indexes addObject:@(i)];
                break;
            }
        }
    }
    self.visible = indexes;
    [self.table reloadData];
    NSUInteger row = [self.visible indexOfObject:@(self.selectedIndex)];
    if (row != NSNotFound) [self.table selectRowIndexes:[NSIndexSet indexSetWithIndex:row] byExtendingSelection:NO];
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)table { return self.visible.count; }
- (NSView *)tableView:(NSTableView *)table viewForTableColumn:(NSTableColumn *)column row:(NSInteger)row {
    NSString *text = [self valueForEntry:self.terms[self.visible[row].unsignedIntegerValue] key:column.identifier];
    NSTextField *label = SSLabelField(text, 12, NSFontWeightRegular, NSColor.labelColor);
    label.toolTip = text;
    return label;
}
- (void)tableViewSelectionDidChange:(NSNotification *)notification {
    NSInteger row = self.table.selectedRow;
    if (row < 0 || row >= (NSInteger)self.visible.count) return;
    self.selectedIndex = self.visible[row].integerValue;
    NSDictionary *term = self.terms[self.selectedIndex];
    for (NSString *key in self.inputs) self.inputs[key].stringValue = [self valueForEntry:term key:key];
    self.removeButton.enabled = YES;
}
- (void)clearTerm:(id)sender {
    [self.table deselectAll:nil];
    self.selectedIndex = -1;
    self.removeButton.enabled = NO;
    for (NSTextField *input in self.inputs.allValues) input.stringValue = @"";
    [self.window makeFirstResponder:self.inputs[@"name"]];
}
- (void)updateTerm:(id)sender {
    NSMutableDictionary *entry = [NSMutableDictionary dictionary];
    for (NSString *key in self.inputs) {
        NSString *value = Trim(self.inputs[key].stringValue);
        if ([@[@"synonyms", @"related"] containsObject:key]) {
            NSMutableArray *list = [NSMutableArray array];
            for (NSString *item in [value componentsSeparatedByCharactersInSet:[NSCharacterSet characterSetWithCharactersInString:@",，"]]) {
                if (Trim(item).length) [list addObject:Trim(item)];
            }
            entry[key] = list;
        } else {
            entry[key] = value;
        }
    }
    if (!SSString(entry, @"name").length) { [self showErrorText:@"填写标准术语名称。"]; return; }
    if (self.selectedIndex < 0) {
        self.selectedIndex = self.terms.count;
        [self.terms addObject:entry];
    } else {
        self.terms[self.selectedIndex] = entry;
    }
    self.search.stringValue = @"";
    self.message.hidden = YES;
    [self filter:nil];
}
- (void)removeTerm:(id)sender {
    if (self.selectedIndex < 0) return;
    [self.terms removeObjectAtIndex:self.selectedIndex];
    [self clearTerm:nil];
    [self filter:nil];
}
- (void)loadTerms:(NSDictionary *)loaded {
    self.terms = [SSArray(loaded, @"terms") mutableCopy];
    self.glossaryName.stringValue = SSString(loaded, @"name");
    self.search.stringValue = @"";
    self.message.hidden = YES;
    [self clearTerm:nil];
    [self filter:nil];
}
- (void)importTerms:(id)sender {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.allowedContentTypes = @[[UTType typeWithFilenameExtension:@"xlsx"] ?: UTTypeData, UTTypeCommaSeparatedText, UTTypeJSON];
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSError *error = nil;
        NSDictionary *imported = SSRun(@{@"command":@"openGlossary", @"path":panel.URL.path}, &error);
        if (imported) [self loadTerms:imported[@"glossary"]];
        else [self showErrorText:error.localizedDescription];
    }];
}
- (void)extractTerms:(id)sender {
    NSError *error = nil;
    NSDictionary *extracted = SSRun(@{@"command":@"glossaryFromModel", @"model":self.document.model}, &error);
    if (extracted) [self loadTerms:extracted[@"glossary"]];
    else [self showErrorText:error.localizedDescription];
}
- (NSDictionary *)modelWithGlossary {
    NSError *error = nil;
    NSDictionary *result = SSRun(@{@"command":@"setGlossary", @"model":self.document.model, @"glossary":self.glossary}, &error);
    if (!result) [self showErrorText:error.localizedDescription];
    return result[@"model"];
}
- (void)exportTerms:(id)sender {
    NSDictionary *model = [self modelWithGlossary];
    if (!model[@"glossary"]) return;
    NSError *error = nil;
    NSData *data = [NSJSONSerialization dataWithJSONObject:model[@"glossary"] options:NSJSONWritingPrettyPrinted | NSJSONWritingSortedKeys error:&error];
    if (!data) { [self showErrorText:error.localizedDescription]; return; }
    NSSavePanel *panel = [NSSavePanel savePanel];
    panel.allowedContentTypes = @[UTTypeJSON];
    panel.nameFieldStringValue = [Trim(self.glossaryName.stringValue) stringByAppendingPathExtension:@"json"];
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSError *error = nil;
        if (![data writeToURL:panel.URL options:NSDataWritingAtomic error:&error]) [self showErrorText:error.localizedDescription];
    }];
}
- (void)save:(id)sender {
    NSDictionary *model = [self modelWithGlossary];
    if (!model) return;
    if (![model isEqual:self.document.model]) [self.document replaceModel:model actionName:@"修改企业术语表"];
    [self finish];
}
@end

void SSEditGlossary(NSWindow *parent, SSDocument *document) {
    SSGlossarySheet *sheet = [[SSGlossarySheet alloc] init];
    sheet.document = document;
    [sheet present:parent];
}
