#import "Shared.h"
#import "libengine.h"

NSString * const SSModelType = @"com.pdmix.model";
NSString * const SSModelChanged = @"PDMixModelChanged";
NSString * const SSCardPasteboardType = @"com.pdmix.table";
const CGFloat SSCardWidth = 254;
const NSInteger SSVisibleColumns = 7;

NSString *SSString(NSDictionary *row, NSString *key) {
    id value = row[key];
    return [value isKindOfClass:NSString.class] ? value : @"";
}

NSArray *SSArray(NSDictionary *row, NSString *key) {
    id value = row[key];
    return [value isKindOfClass:NSArray.class] ? value : @[];
}

NSDictionary *SSRow(NSArray<NSDictionary *> *rows, NSString *identifier) {
    for (NSDictionary *row in rows) {
        if ([SSString(row, @"id") isEqualToString:identifier]) return row;
    }
    return nil;
}

NSString *SSLabel(NSDictionary *table) {
    NSString *owner = SSString(table, @"owner");
    NSString *code = SSString(table, @"code");
    return owner.length ? [NSString stringWithFormat:@"%@.%@", owner, code] : code;
}

NSString *SSGraphName(NSDictionary *object) {
    NSDictionary *attributes = object[@"attributes"];
    NSString *title = [object[@"class"] isEqual:@"Requirement"] ? SSString(attributes, @"Requirement.Title") : @"";
    if (!title.length) title = SSString(attributes, @"Name");
    if (!title.length) title = SSString(attributes, @"Code");
    return title.length ? title : SSString(object, @"class");
}

NSDictionary<NSString *, NSString *> *SSModelTypes(void) {
    return @{@"pdm":@"物理数据模型", @"cdm":@"概念数据模型", @"ldm":@"逻辑数据模型", @"bpm":@"业务流程模型",
        @"eam":@"企业架构模型", @"oom":@"面向对象模型", @"xsm":@"XML 模型", @"dmm":@"数据移动模型",
        @"rqm":@"需求模型", @"fem":@"自由模型", @"prj":@"项目", @"iam":@"影响分析模型"};
}

NSArray<NSArray<NSString *> *> *SSDialects(void) {
    return @[@[@"postgres", @"PostgreSQL"], @[@"mysql", @"MySQL"], @[@"oracle", @"Oracle"],
             @[@"sqlserver", @"SQL Server"], @[@"sqlite", @"SQLite"], @[@"dameng", @"达梦 (Dameng)"],
             @[@"hana", @"SAP HANA"], @[@"ansi", @"ANSI SQL"]];
}

NSString *SSDialectName(NSString *dialect) {
    for (NSArray *row in SSDialects()) if ([row.firstObject isEqualToString:dialect]) return row.lastObject;
    return dialect;
}

static NSColor *Adaptive(NSString *name, NSColor *light, NSColor *dark) {
    return [NSColor colorWithName:name dynamicProvider:^NSColor *(NSAppearance *appearance) {
        NSString *match = [appearance bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]];
        return [match isEqualToString:NSAppearanceNameDarkAqua] ? dark : light;
    }];
}

NSColor *SSIndigo(void) {
    static NSColor *color;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        color = Adaptive(@"SchemaBlue", [NSColor colorWithSRGBRed:.18 green:.34 blue:.80 alpha:1],
                         [NSColor colorWithSRGBRed:.45 green:.61 blue:1 alpha:1]);
    });
    return color;
}

NSColor *SSCanvasColor(void) {
    static NSColor *color;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        color = Adaptive(@"SchemaCanvas", [NSColor colorWithSRGBRed:.963 green:.972 blue:.988 alpha:1],
                         [NSColor colorWithSRGBRed:.104 green:.119 blue:.155 alpha:1]);
    });
    return color;
}

NSColor *SSCardColor(void) {
    static NSColor *color;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        color = Adaptive(@"SchemaCard", [NSColor colorWithSRGBRed:1 green:1 blue:1 alpha:1],
                         [NSColor colorWithSRGBRed:.154 green:.170 blue:.219 alpha:1]);
    });
    return color;
}

NSColor *SSRuleColor(void) {
    return [NSColor.separatorColor colorWithAlphaComponent:.22];
}

NSImage *SSSymbol(NSString *name, NSString *label) {
    return [NSImage imageWithSystemSymbolName:name accessibilityDescription:label];
}

NSTextField *SSLabelField(NSString *text, CGFloat size, NSFontWeight weight, NSColor *color) {
    NSTextField *field = [NSTextField labelWithString:text ?: @""];
    field.font = [NSFont systemFontOfSize:size weight:weight];
    field.textColor = color;
    field.lineBreakMode = NSLineBreakByTruncatingTail;
    return field;
}

NSStackView *SSStack(NSArray<NSView *> *views, NSUserInterfaceLayoutOrientation orientation, CGFloat spacing) {
    NSStackView *stack = [NSStackView stackViewWithViews:views];
    stack.orientation = orientation;
    stack.alignment = orientation == NSUserInterfaceLayoutOrientationVertical ? NSLayoutAttributeLeading : NSLayoutAttributeCenterY;
    stack.spacing = spacing;
    return stack;
}

NSScrollView *SSScroll(NSView *documentView, BOOL horizontal) {
    NSScrollView *scroll = [[NSScrollView alloc] init];
    scroll.drawsBackground = NO;
    scroll.borderType = NSNoBorder;
    scroll.hasVerticalScroller = YES;
    scroll.hasHorizontalScroller = horizontal;
    scroll.autohidesScrollers = YES;
    scroll.documentView = documentView;
    return scroll;
}

NSButton *SSButton(NSString *label, NSString *symbol, id target, SEL action) {
    NSButton *button;
    if (symbol) {
        button = [NSButton buttonWithTitle:label image:SSSymbol(symbol, label) target:target action:action];
        button.imagePosition = label.length ? NSImageLeading : NSImageOnly;
    } else {
        button = [NSButton buttonWithTitle:label target:target action:action];
    }
    button.bezelStyle = NSBezelStyleAutomatic;
    return button;
}

NSError *SSError(NSString *message) {
    return [NSError errorWithDomain:@"com.pdmix.error" code:1
                          userInfo:@{NSLocalizedDescriptionKey: message ?: @"建模操作失败"}];
}

NSDictionary *SSRun(NSDictionary *request, NSError **error) {
    NSData *data = [NSJSONSerialization dataWithJSONObject:request options:0 error:error];
    if (!data) return nil;
    NSString *encoded = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
    char *output = SSPerform((char *)encoded.UTF8String);
    if (!output) {
        if (error) *error = SSError(@"建模引擎未返回结果");
        return nil;
    }
    NSData *result = [NSData dataWithBytesNoCopy:output length:strlen(output) freeWhenDone:YES];
    id object = [NSJSONSerialization JSONObjectWithData:result options:0 error:error];
    if (![object isKindOfClass:NSDictionary.class]) return nil;
    if ([object[@"error"] isKindOfClass:NSString.class]) {
        if (error) *error = SSError(object[@"error"]);
        return nil;
    }
    return object;
}

void SSShowError(NSWindow *window, NSError *error) {
    NSAlert *alert = [NSAlert alertWithError:error ?: SSError(@"建模操作失败")];
    if (window) [alert beginSheetModalForWindow:window completionHandler:nil];
    else [alert runModal];
}
void SSChooseJavaSource(NSWindow *window, void (^completion)(NSURL *, NSString *)) {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.canChooseDirectories = YES;
    panel.canChooseFiles = NO;
    panel.prompt = @"读取源码";
    panel.message = @"选择包含 Java 源码的目录。";
    NSTextField *jdk = [[NSTextField alloc] initWithFrame:NSMakeRect(0, 0, 360, 25)];
    jdk.placeholderString = @"JDK 17+ 主目录（可选，例如 …/Contents/Home）";
    jdk.accessibilityLabel = @"JDK 主目录";
    panel.accessoryView = jdk;
    panel.accessoryViewDisclosed = YES;
    void (^finish)(NSModalResponse) = ^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSString *home = [jdk.stringValue stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
        completion(panel.URL, home.stringByExpandingTildeInPath);
    };
    if (window) [panel beginSheetModalForWindow:window completionHandler:finish];
    else [panel beginWithCompletionHandler:finish];
}
