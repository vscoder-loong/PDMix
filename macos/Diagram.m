#import "Diagram.h"

static CGFloat const RowHeight = 26;
static CGFloat const HeaderHeight = 59;
static CGFloat const CanvasInset = 48;
static CGFloat const TimelineLabelWidth = 286;
static CGFloat const TimelineAxisHeight = 72;
static CGFloat const TimelineRowHeight = 48;

@interface SSDiagram ()
@property NSMutableDictionary<NSString *, NSValue *> *boxes;
@property NSMutableDictionary<NSString *, NSBezierPath *> *links;
@property NSPoint origin;
@property NSString *dragID;
@property NSPoint dragStart;
@property NSPoint dragPosition;
@property BOOL dragged;
@property NSString *relationshipStartID;
@property BOOL relationshipDragPending;
@property NSPoint relationshipDragStart;
@property NSValue *relationshipPreview;
- (NSDictionary *)timelineMetrics;
- (void)drawTimeline;
@end

@implementation SSDiagram

- (instancetype)initWithFrame:(NSRect)frame {
    self = [super initWithFrame:frame];
    if (self) {
        _zoom = 1;
        _boxes = [NSMutableDictionary dictionary];
        _links = [NSMutableDictionary dictionary];
        _model = @{};
        _selectedTable = @"";
        _selectedReference = @"";
        _relationshipStartID = @"";
        [self setAccessibilityLabel:@"物理数据模型画布"];
    }
    return self;
}
- (BOOL)isFlipped { return YES; }
- (BOOL)isOpaque { return YES; }
- (BOOL)acceptsFirstResponder { return YES; }
- (void)viewDidChangeEffectiveAppearance {
    [super viewDidChangeEffectiveAppearance];
    self.needsDisplay = YES;
}

- (void)setModel:(NSDictionary *)model {
    _model = [model copy];
    if (_model[@"timeline"]) self.relationshipTool = @"";
    [self updateGeometry];
}
- (void)setRelationshipTool:(NSString *)relationshipTool {
    _relationshipTool = [relationshipTool copy] ?: @"";
    self.relationshipStartID = @"";
    self.relationshipDragPending = NO;
    self.relationshipPreview = nil;
    [self.window invalidateCursorRectsForView:self];
    self.needsDisplay = YES;
}
- (void)setSelectedTable:(NSString *)selectedTable {
    _selectedTable = [selectedTable copy] ?: @"";
    self.needsDisplay = YES;
}
- (void)setSelectedReference:(NSString *)selectedReference {
    _selectedReference = [selectedReference copy] ?: @"";
    self.needsDisplay = YES;
}

- (CGFloat)heightForTable:(NSDictionary *)table {
    if (table[@"inheritanceSymbol"]) return 22;
    if (table[@"barkerSymbol"]) return [table[@"barkerSymbol"][@"height"] doubleValue];
    return [self heightForColumns:SSArray(table, @"columns").count];
}

- (CGFloat)heightForColumns:(NSUInteger)count {
    NSUInteger limit = (NSUInteger)SSVisibleColumns;
    return HeaderHeight + 3 + MIN(count, limit)*RowHeight + (count > limit ? 21 : 0);
}

- (CGFloat)widthForTable:(NSDictionary *)table {
    if (table[@"inheritanceSymbol"]) return 32;
    if (table[@"barkerSymbol"]) return [table[@"barkerSymbol"][@"width"] doubleValue];
    return SSCardWidth;
}

- (NSPoint)positionForTable:(NSDictionary *)table {
    NSDictionary *p = table[@"position"];
    NSPoint position = NSMakePoint([p[@"x"] doubleValue], [p[@"y"] doubleValue]);
    if (self.dragged && table[@"barkerSymbol"] && ![table[@"id"] isEqual:self.dragID]) {
        NSArray *cards = SSArray(self.model, @"tables");
        for (NSString *parent = SSString(table[@"barkerSymbol"], @"parentID"); parent.length; ) {
            NSDictionary *ancestor = SSRow(cards, parent);
            if ([parent isEqual:self.dragID]) {
                NSDictionary *original = ancestor[@"position"];
                return NSMakePoint(position.x+self.dragPosition.x-[original[@"x"] doubleValue],
                                   position.y+self.dragPosition.y-[original[@"y"] doubleValue]);
            }
            parent = SSString(ancestor[@"barkerSymbol"], @"parentID");
        }
    }
    if ([SSString(table, @"id") isEqualToString:self.dragID] && self.dragged) return self.dragPosition;
    return position;
}

- (NSRect)boundsOfTables {
    if (self.model[@"timeline"]) {
        NSDictionary *metrics = [self timelineMetrics];
        return NSMakeRect(0, 0, [metrics[@"width"] doubleValue], [metrics[@"height"] doubleValue]);
    }
    NSRect total = NSZeroRect;
    for (NSDictionary *table in SSArray(self.model, @"tables")) {
        NSDictionary *p = table[@"position"];
        NSRect rect = NSMakeRect([p[@"x"] doubleValue], [p[@"y"] doubleValue], [self widthForTable:table], [self heightForTable:table]);
        total = NSIsEmptyRect(total) ? rect : NSUnionRect(total, rect);
    }
    return total;
}

- (void)updateGeometry {
    NSSize viewport = self.enclosingScrollView.contentSize;
    NSRect modelBounds = [self boundsOfTables];
    NSSize size = NSMakeSize(MAX(viewport.width, (modelBounds.size.width + CanvasInset*2)*self.zoom),
                             MAX(viewport.height, (modelBounds.size.height + CanvasInset*2)*self.zoom));
    self.origin = NSMakePoint((size.width - modelBounds.size.width*self.zoom)/2 - NSMinX(modelBounds)*self.zoom,
                              (size.height - modelBounds.size.height*self.zoom)/2 - NSMinY(modelBounds)*self.zoom);
    if (!NSEqualSizes(self.frame.size, size)) [self setFrameSize:size];
    [self updateBoxes];
}

- (void)updateBoxes {
    [self.boxes removeAllObjects];
    if (self.model[@"timeline"]) {
        NSDictionary *metrics = [self timelineMetrics];
        CGFloat width = [metrics[@"width"] doubleValue];
        NSArray *items = SSArray(self.model[@"timeline"], @"items");
        for (NSUInteger index = 0; index < items.count; index++) {
            NSDictionary *item = items[index];
            NSRect row = NSMakeRect(0, TimelineAxisHeight + index * TimelineRowHeight, width, TimelineRowHeight);
            self.boxes[SSString(item, @"id")] = [NSValue valueWithRect:row];
        }
        self.needsDisplay = YES;
        return;
    }
    for (NSDictionary *table in SSArray(self.model, @"tables")) {
        NSPoint p = [self positionForTable:table];
        NSRect box = NSMakeRect(p.x, p.y, [self widthForTable:table], [self heightForTable:table]);
        self.boxes[SSString(table, @"id")] = [NSValue valueWithRect:box];
    }
    self.needsDisplay = YES;
}

- (SSDiagram *)exportViewWithMaximumSide:(CGFloat)maximum {
    SSDiagram *render = [[SSDiagram alloc] initWithFrame:NSZeroRect];
    NSRect bounds = [self boundsOfTables];
    render.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
    render.zoom = MIN(1, maximum / MAX(bounds.size.width + 2 * CanvasInset, bounds.size.height + 2 * CanvasInset));
    render.model = self.model;
    return render;
}

- (NSData *)dataForExportFormat:(NSString *)format error:(NSError **)error {
    return [self dataForExportFormat:format maximumSide:8192 error:error];
}

- (NSData *)imageForReport:(NSError **)error {
    return [self dataForExportFormat:@"png" maximumSide:1800 error:error];
}

- (NSData *)dataForExportFormat:(NSString *)format maximumSide:(CGFloat)maximum error:(NSError **)error {
    if (!SSArray(self.model, @"tables").count) {
        if (error) *error = SSError(@"当前图没有可导出的符号。");
        return nil;
    }
    SSDiagram *render = [self exportViewWithMaximumSide:maximum];
    if ([format isEqual:@"pdf"]) return [render dataWithPDFInsideRect:render.bounds];
    NSBitmapImageRep *bitmap = [render bitmapImageRepForCachingDisplayInRect:render.bounds];
    if (bitmap) {
        [render cacheDisplayInRect:render.bounds toBitmapImageRep:bitmap];
        BOOL jpeg = [format isEqual:@"jpeg"];
        NSData *data = [bitmap representationUsingType:jpeg ? NSBitmapImageFileTypeJPEG : NSBitmapImageFileTypePNG
            properties:jpeg ? @{NSImageCompressionFactor:@.93} : @{}];
        if (data) return data;
    }
    if (error) *error = SSError(@"图形无法渲染。");
    return nil;
}

- (void)printDiagram:(NSWindow *)parent {
    if (!SSArray(self.model, @"tables").count) return;
    SSDiagram *render = [self exportViewWithMaximumSide:8192];
    NSPrintInfo *settings = NSPrintInfo.sharedPrintInfo.copy;
    settings.horizontalPagination = NSPrintingPaginationModeFit;
    settings.verticalPagination = NSPrintingPaginationModeFit;
    NSPrintOperation *operation = [NSPrintOperation printOperationWithView:render printInfo:settings];
    [operation runOperationModalForWindow:parent delegate:nil didRunSelector:nil contextInfo:NULL];
}

- (void)fit {
    NSRect bounds = [self boundsOfTables];
    NSSize viewport = self.enclosingScrollView.contentSize;
    if (NSIsEmptyRect(bounds) || viewport.width < 1 || viewport.height < 1) return;
    self.zoom = MAX(.18, MIN(1.08, MIN(viewport.width/(bounds.size.width + CanvasInset*2),
                                      viewport.height/(bounds.size.height + CanvasInset*2))));
    [self updateGeometry];
    [self scrollPoint:NSZeroPoint];
}

- (void)revealTable:(NSString *)identifier {
    NSValue *value = self.boxes[identifier];
    if (!value) return;
    NSRect rect = value.rectValue;
    rect.origin.x = rect.origin.x*self.zoom + self.origin.x;
    rect.origin.y = rect.origin.y*self.zoom + self.origin.y;
    rect.size.width *= self.zoom;
    rect.size.height *= self.zoom;
    [self scrollRectToVisible:NSInsetRect(rect, -24, -24)];
}

- (void)drawRect:(NSRect)dirty {
    [SSCanvasColor() setFill];
    NSRectFill(dirty);
    if (self.model[@"timeline"]) {
        [NSGraphicsContext saveGraphicsState];
        NSAffineTransform *transform = [NSAffineTransform transform];
        [transform translateXBy:self.origin.x yBy:self.origin.y];
        [transform scaleBy:self.zoom];
        [transform concat];
        [self drawTimeline];
        [NSGraphicsContext restoreGraphicsState];
        return;
    }
    [self drawGridIn:dirty];
    [NSGraphicsContext saveGraphicsState];
    NSAffineTransform *transform = [NSAffineTransform transform];
    [transform translateXBy:self.origin.x yBy:self.origin.y];
    [transform scaleBy:self.zoom];
    [transform concat];
    NSRect visible = NSMakeRect((dirty.origin.x-self.origin.x)/self.zoom, (dirty.origin.y-self.origin.y)/self.zoom,
                                dirty.size.width/self.zoom, dirty.size.height/self.zoom);
    NSMutableSet *foreign = [NSMutableSet set];
    [self.links removeAllObjects];
    for (NSDictionary *table in SSArray(self.model, @"tables")) {
        NSRect box = [self.boxes[SSString(table, @"id")] rectValue];
        if ([self isBarkerContainer:table] && NSIntersectsRect(box, visible)) {
            [self drawBarkerContainer:table rect:box];
        }
    }
    for (NSDictionary *ref in SSArray(self.model, @"references")) {
        for (NSDictionary *pair in SSArray(ref, @"pairs")) [foreign addObject:SSString(pair, @"child")];
        [self drawReference:ref];
    }
    NSInteger i = 0;
    for (NSDictionary *table in SSArray(self.model, @"tables")) {
        NSRect box = [self.boxes[SSString(table, @"id")] rectValue];
        if (NSIntersectsRect(NSInsetRect(box, -12, -12), visible)) {
            [self drawTable:table rect:box index:i foreignColumns:foreign];
        }
        i++;
    }
    if (self.relationshipPreview) {
        NSRect source = self.boxes[self.relationshipStartID].rectValue;
        NSBezierPath *preview = [NSBezierPath bezierPath];
        [preview moveToPoint:NSMakePoint(NSMidX(source), NSMidY(source))];
        [preview lineToPoint:self.relationshipPreview.pointValue];
        CGFloat dash[] = {5, 4};
        [preview setLineDash:dash count:2 phase:0];
        preview.lineWidth = 2;
        [NSColor.controlAccentColor setStroke];
        [preview stroke];
    }
    [NSGraphicsContext restoreGraphicsState];
}

- (void)drawGridIn:(NSRect)dirty {
    CGFloat step = 20;
    CGFloat startX = floor(NSMinX(dirty)/step)*step, startY = floor(NSMinY(dirty)/step)*step;
    NSBezierPath *dots = [NSBezierPath bezierPath];
    for (CGFloat y = startY; y <= NSMaxY(dirty); y += step) {
        for (CGFloat x = startX; x <= NSMaxX(dirty); x += step) {
            [dots appendBezierPathWithOvalInRect:NSMakeRect(x, y, 1.45, 1.45)];
        }
    }
    [[SSIndigo() colorWithAlphaComponent:.17] setFill];
    [dots fill];
}

static void DrawText(NSString *text, NSRect rect, NSFont *font, NSColor *color, NSTextAlignment alignment) {
    NSMutableParagraphStyle *style = [[NSMutableParagraphStyle alloc] init];
    style.alignment = alignment;
    style.lineBreakMode = NSLineBreakByTruncatingTail;
    [text drawInRect:rect withAttributes:@{NSFontAttributeName:font, NSForegroundColorAttributeName:color,
                                         NSParagraphStyleAttributeName:style}];
}

static NSBezierPath *Rounded(NSRect r, CGFloat radius) {
    return [NSBezierPath bezierPathWithRoundedRect:r xRadius:radius yRadius:radius];
}

static void Fill(NSBezierPath *path, NSColor *color) {
    [color setFill];
    [path fill];
}

static NSDate *ParseTimelineDate(NSString *value) {
    if (!value.length) return nil;
    static NSISO8601DateFormatter *formatter;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        formatter = [[NSISO8601DateFormatter alloc] init];
        formatter.formatOptions = NSISO8601DateFormatWithFullDate;
    });
    return [formatter dateFromString:value];
}

- (NSDictionary *)timelineMetrics {
    NSDictionary *timeline = self.model[@"timeline"];
    NSDate *start = ParseTimelineDate(SSString(timeline, @"startDate"));
    NSDate *end = ParseTimelineDate(SSString(timeline, @"endDate"));
    BOOL hasDates = start || end;
    if (!start && end) start = end;
    if (!end && start) end = start;
    if (!start) {
        NSDateComponents *components = [[NSDateComponents alloc] init];
        components.year = [NSCalendar.currentCalendar component:NSCalendarUnitYear fromDate:NSDate.date];
        components.month = 1;
        components.day = 1;
        start = [NSCalendar.currentCalendar dateFromComponents:components];
        end = [NSCalendar.currentCalendar dateByAddingUnit:NSCalendarUnitYear value:1 toDate:start options:0];
    }
    NSTimeInterval duration = [end timeIntervalSinceDate:start];
    if (duration < 86400) {
        start = [start dateByAddingTimeInterval:-15 * 86400];
        end = [end dateByAddingTimeInterval:15 * 86400];
        duration = [end timeIntervalSinceDate:start];
    }
    CGFloat months = MAX(1, duration / (30.4375 * 86400));
    CGFloat chartWidth = MAX(720, MIN(12000, ceil(months) * 84));
    CGFloat chartStart = TimelineLabelWidth;
    CGFloat width = chartStart + chartWidth + 52;
    CGFloat height = TimelineAxisHeight + SSArray(timeline, @"items").count * TimelineRowHeight + 30;
    return @{ @"start":start, @"end":end, @"duration":@(duration), @"chartStart":@(chartStart),
        @"chartWidth":@(chartWidth), @"width":@(width), @"height":@(height),
        @"hasDates":@(hasDates), @"months":@(months) };
}

- (void)drawTimeline {
    NSDictionary *timeline = self.model[@"timeline"];
    NSArray *items = SSArray(timeline, @"items");
    NSDictionary *metrics = [self timelineMetrics];
    NSDate *start = metrics[@"start"];
    NSDate *end = metrics[@"end"];
    CGFloat chartStart = [metrics[@"chartStart"] doubleValue];
    CGFloat chartWidth = [metrics[@"chartWidth"] doubleValue];
    CGFloat duration = [metrics[@"duration"] doubleValue];
    CGFloat width = [metrics[@"width"] doubleValue];

    DrawText(@"计划", NSMakeRect(20, 20, 115, 20), [NSFont systemFontOfSize:11 weight:NSFontWeightSemibold],
        NSColor.secondaryLabelColor, NSTextAlignmentLeft);
    if (![metrics[@"hasDates"] boolValue]) {
        DrawText(@"日期未设置", NSMakeRect(chartStart, 22, 150, 20), [NSFont systemFontOfSize:12 weight:NSFontWeightMedium],
            NSColor.secondaryLabelColor, NSTextAlignmentLeft);
    } else {
        NSCalendar *calendar = NSCalendar.currentCalendar;
        NSDateComponents *monthStart = [calendar components:NSCalendarUnitYear|NSCalendarUnitMonth fromDate:start];
        monthStart.day = 1;
        NSDate *tick = [calendar dateFromComponents:monthStart];
        NSInteger stepMonths = [metrics[@"months"] doubleValue] > 60 ? 12 : ([metrics[@"months"] doubleValue] > 18 ? 3 : 1);
        NSDateFormatter *labelFormatter = [[NSDateFormatter alloc] init];
        labelFormatter.locale = [NSLocale localeWithLocaleIdentifier:@"zh_CN"];
        labelFormatter.dateFormat = stepMonths == 1 ? @"M月" : (stepMonths == 12 ? @"yyyy年" : @"yyyy年M月");
        while ([tick compare:end] != NSOrderedDescending) {
            CGFloat x = chartStart + [tick timeIntervalSinceDate:start] / duration * chartWidth;
            NSBezierPath *line = [NSBezierPath bezierPath];
            [line moveToPoint:NSMakePoint(x, TimelineAxisHeight-9)];
            [line lineToPoint:NSMakePoint(x, TimelineAxisHeight + items.count * TimelineRowHeight)];
            [SSRuleColor() setStroke];
            line.lineWidth = .7;
            [line stroke];
            DrawText([labelFormatter stringFromDate:tick], NSMakeRect(x+4, 31, 84, 18),
                [NSFont systemFontOfSize:10 weight:NSFontWeightMedium], NSColor.secondaryLabelColor, NSTextAlignmentLeft);
            tick = [calendar dateByAddingUnit:NSCalendarUnitMonth value:stepMonths toDate:tick options:0];
        }
    }

    NSDictionary<NSString *, NSColor *> *colors = @{
        @"Program":NSColor.systemPurpleColor, @"Project":NSColor.systemBlueColor,
        @"Phase":NSColor.systemTealColor, @"Goal":NSColor.systemOrangeColor,
        @"Initiative":SSIndigo(),
    };
    NSDictionary<NSString *, NSString *> *labels = @{
        @"Program":@"计划", @"Project":@"项目", @"Phase":@"阶段", @"Goal":@"目标", @"Initiative":@"举措",
    };
    for (NSUInteger index = 0; index < items.count; index++) {
        NSDictionary *item = items[index];
        NSString *identifier = SSString(item, @"id");
        CGFloat y = TimelineAxisHeight + index * TimelineRowHeight;
        NSRect row = NSMakeRect(0, y, width, TimelineRowHeight);
        if ([identifier isEqual:self.selectedTable]) {
            Fill([NSBezierPath bezierPathWithRect:row], [SSIndigo() colorWithAlphaComponent:.075]);
        } else if (index % 2 == 1) {
            Fill([NSBezierPath bezierPathWithRect:row], [NSColor.labelColor colorWithAlphaComponent:.018]);
        }
        [SSRuleColor() setStroke];
        NSBezierPath *separator = [NSBezierPath bezierPath];
        [separator moveToPoint:NSMakePoint(0, NSMaxY(row))];
        [separator lineToPoint:NSMakePoint(width, NSMaxY(row))];
        [separator stroke];

        CGFloat indent = MIN(5, [item[@"depth"] doubleValue]) * 17;
        NSString *name = SSString(item, @"name");
        DrawText(name, NSMakeRect(20+indent, y+7, MAX(70, chartStart-46-indent), 18),
            [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold], NSColor.labelColor, NSTextAlignmentLeft);
        NSMutableArray *details = [NSMutableArray array];
        NSString *classLabel = labels[SSString(item, @"class")];
        if (classLabel.length) [details addObject:classLabel];
        if (SSString(item, @"status").length) [details addObject:SSString(item, @"status")];
        if (SSString(item, @"owner").length) [details addObject:[NSString stringWithFormat:@"负责人 %@", SSString(item, @"owner")]];
        DrawText([details componentsJoinedByString:@" · "], NSMakeRect(20+indent, y+26, MAX(70, chartStart-46-indent), 15),
            [NSFont systemFontOfSize:10 weight:NSFontWeightRegular], NSColor.secondaryLabelColor, NSTextAlignmentLeft);

        NSDate *itemStart = ParseTimelineDate(SSString(item, @"startDate"));
        NSDate *itemEnd = ParseTimelineDate(SSString(item, @"endDate"));
        if (!itemStart) itemStart = itemEnd;
        if (!itemEnd) itemEnd = itemStart;
        if (!itemStart || !itemEnd || ![metrics[@"hasDates"] boolValue]) continue;
        CGFloat left = chartStart + [itemStart timeIntervalSinceDate:start] / duration * chartWidth;
        CGFloat right = chartStart + [itemEnd timeIntervalSinceDate:start] / duration * chartWidth;
        left = MAX(chartStart, MIN(chartStart+chartWidth, left));
        right = MAX(chartStart, MIN(chartStart+chartWidth, right));
        NSColor *accent = colors[SSString(item, @"class")] ?: SSIndigo();
        if ([SSString(item, @"class") isEqual:@"Goal"] || fabs(right-left) < 3) {
            Fill([NSBezierPath bezierPathWithOvalInRect:NSMakeRect(left-5, y+18, 10, 10)], accent);
            continue;
        }
        CGFloat barWidth = MAX(6, right-left);
        NSRect bar = NSMakeRect(left, y+15, barWidth, 18);
        Fill(Rounded(bar, 8), [accent colorWithAlphaComponent:.19]);
        [accent setStroke];
        NSBezierPath *outline = Rounded(bar, 8);
        outline.lineWidth = 1;
        [outline stroke];
        double progress = [SSString(item, @"progress") doubleValue];
        if (progress > 0 && progress <= 1) progress *= 100;
        progress = MIN(100, MAX(0, progress));
        if (progress > 0) {
            NSRect completed = NSMakeRect(left, y+27, MAX(3, barWidth * progress / 100), 6);
            Fill(Rounded(completed, 3), accent);
        }
        NSString *dateLabel = SSString(item, @"startDate").length && SSString(item, @"endDate").length ?
            [NSString stringWithFormat:@"%@ – %@", SSString(item, @"startDate"), SSString(item, @"endDate")] :
            (SSString(item, @"startDate").length ? SSString(item, @"startDate") : SSString(item, @"endDate"));
        DrawText(dateLabel, NSMakeRect(MIN(left+barWidth+8, width-150), y+16, 144, 17),
            [NSFont monospacedSystemFontOfSize:9 weight:NSFontWeightRegular], NSColor.secondaryLabelColor, NSTextAlignmentLeft);
    }

    NSDate *today = NSDate.date;
    if ([metrics[@"hasDates"] boolValue] && [today compare:start] != NSOrderedAscending && [today compare:end] != NSOrderedDescending) {
        CGFloat x = chartStart + [today timeIntervalSinceDate:start] / duration * chartWidth;
        NSBezierPath *marker = [NSBezierPath bezierPath];
        [marker moveToPoint:NSMakePoint(x, TimelineAxisHeight-10)];
        [marker lineToPoint:NSMakePoint(x, TimelineAxisHeight + items.count * TimelineRowHeight)];
        [NSColor.systemRedColor setStroke];
        marker.lineWidth = 1.3;
        CGFloat dash[] = {4, 3};
        [marker setLineDash:dash count:2 phase:0];
        [marker stroke];
        DrawText(@"今天", NSMakeRect(x+4, 13, 36, 16), [NSFont systemFontOfSize:9 weight:NSFontWeightMedium],
            NSColor.systemRedColor, NSTextAlignmentLeft);
    }
}

static void DrawIcon(NSString *symbol, NSRect rect, NSColor *color, CGFloat size) {
    NSImage *image = SSSymbol(symbol, @"");
    NSImageSymbolConfiguration *config = [NSImageSymbolConfiguration configurationWithPointSize:size weight:NSFontWeightSemibold];
    config = [config configurationByApplyingConfiguration:
              [NSImageSymbolConfiguration configurationWithPaletteColors:@[color]]];
    image = [image imageWithSymbolConfiguration:config];
    NSSize fitted = image.size;
    NSRect target = NSMakeRect(NSMidX(rect)-fitted.width/2, NSMidY(rect)-fitted.height/2, fitted.width, fitted.height);
    [image drawInRect:target fromRect:NSZeroRect operation:NSCompositingOperationSourceOver
              fraction:1 respectFlipped:YES hints:nil];
}

- (BOOL)isBarkerContainer:(NSDictionary *)table {
    return table[@"barkerSymbol"] && [self heightForTable:table] > [self heightForColumns:SSArray(table, @"columns").count];
}

- (void)drawBarkerContainer:(NSDictionary *)table rect:(NSRect)box {
    BOOL selected = [self.selectedTable isEqual:table[@"id"]];
    NSBezierPath *shape = Rounded(box, 18);
    Fill(shape, SSCardColor());
    Fill(shape, [SSIndigo() colorWithAlphaComponent:selected ? .09 : .045]);
    [(selected ? SSIndigo() : SSRuleColor()) setStroke];
    shape.lineWidth = selected ? 2 : 1.2;
    [shape stroke];
}

- (void)drawTable:(NSDictionary *)table rect:(NSRect)box index:(NSInteger)index foreignColumns:(NSSet *)foreign {
    NSString *idValue = SSString(table, @"id");
    BOOL selected = [self.selectedTable isEqualToString:idValue];
    NSDictionary *inheritance = table[@"inheritanceSymbol"];
    if (inheritance) {
        if ([inheritance[@"notation"] isEqual:@"idef1x"]) {
            CGFloat x = NSMidX(box), y = NSMinY(box);
            [SSIndigo() setStroke];
            [NSBezierPath strokeLineFromPoint:NSMakePoint(x-11,y+13) toPoint:NSMakePoint(x+11,y+13)];
            if (![inheritance[@"mutuallyExclusive"] boolValue]) {
                NSBezierPath *symbol = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(x-7, y+1, 14, 12)];
                Fill(symbol, SSCardColor());
                symbol.lineWidth = selected ? 2.4 : 1.6;
                [symbol stroke];
                if ([inheritance[@"complete"] boolValue]) {
                    [NSBezierPath strokeLineFromPoint:NSMakePoint(x-11,y+17) toPoint:NSMakePoint(x+11,y+17)];
                }
            }
            return;
        }
        NSPoint center = NSMakePoint(NSMidX(box), NSMinY(box)+10);
        NSBezierPath *symbol = [NSBezierPath bezierPath];
        [symbol appendBezierPathWithArcWithCenter:center radius:10 startAngle:180 endAngle:360];
        [symbol closePath];
        Fill(symbol, SSCardColor());
        [SSIndigo() setStroke];
        symbol.lineWidth = selected ? 2.4 : 1.6;
        [symbol stroke];
        if ([inheritance[@"complete"] boolValue]) {
            [NSBezierPath strokeLineFromPoint:NSMakePoint(center.x-10, center.y+3) toPoint:NSMakePoint(center.x+10, center.y+3)];
        }
        if ([inheritance[@"mutuallyExclusive"] boolValue]) {
            [NSBezierPath strokeLineFromPoint:NSMakePoint(center.x-4, center.y-6) toPoint:NSMakePoint(center.x+4, center.y+1)];
            [NSBezierPath strokeLineFromPoint:NSMakePoint(center.x+4, center.y-6) toPoint:NSMakePoint(center.x-4, center.y+1)];
        }
        return;
    }
    NSArray *columns = SSArray(table, @"columns");
    NSArray *primary = SSArray(table, @"primaryKey");
    NSArray<NSColor *> *colors = @[SSIndigo(), NSColor.systemBlueColor, NSColor.systemTealColor, NSColor.systemPurpleColor];
    NSColor *accent = colors[index % colors.count];
    BOOL container = [self isBarkerContainer:table];
    if (container) box.size.height = [self heightForColumns:columns.count];
    NSBezierPath *outline = Rounded(box, 13);
    if (!container) {
        [NSGraphicsContext saveGraphicsState];
        NSShadow *shadow = [[NSShadow alloc] init];
        shadow.shadowBlurRadius = 11;
        shadow.shadowOffset = NSMakeSize(0, -3);
        shadow.shadowColor = [NSColor.blackColor colorWithAlphaComponent:.11];
        [shadow set];
        Fill(outline, SSCardColor());
        [NSGraphicsContext restoreGraphicsState];
    }

    [NSGraphicsContext saveGraphicsState];
    [outline addClip];
    NSRect header = NSMakeRect(box.origin.x, box.origin.y, box.size.width, HeaderHeight);
    [[accent colorWithAlphaComponent:selected ? .115 : .06] setFill];
    NSRectFillUsingOperation(header, NSCompositingOperationSourceOver);
    [SSRuleColor() setFill];
    NSRectFillUsingOperation(NSMakeRect(NSMinX(box), NSMaxY(header), box.size.width, 1), NSCompositingOperationSourceOver);
    NSRect icon = NSMakeRect(NSMinX(box)+13, NSMinY(box)+13, 32, 32);
    Fill(Rounded(icon, 9), [accent colorWithAlphaComponent:.14]);
    NSString *symbol = SSString(table, @"cardIcon");
    DrawIcon(symbol.length ? symbol : @"tablecells", icon, accent, 15);

    NSString *name = SSString(table, @"name");
    NSString *code = SSLabel(table);
    if ([name isEqualToString:code] || name.length == 0) {
        DrawText(code, NSMakeRect(NSMinX(box)+54, NSMinY(box)+20, 186, 23),
                 [NSFont monospacedSystemFontOfSize:13 weight:NSFontWeightSemibold], NSColor.labelColor, NSTextAlignmentLeft);
    } else {
        DrawText(name, NSMakeRect(NSMinX(box)+54, NSMinY(box)+11, 186, 21),
                 [NSFont systemFontOfSize:14 weight:NSFontWeightSemibold], NSColor.labelColor, NSTextAlignmentLeft);
        DrawText(code, NSMakeRect(NSMinX(box)+54, NSMinY(box)+33, 186, 17),
                 [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular], NSColor.secondaryLabelColor, NSTextAlignmentLeft);
    }

    for (NSUInteger i = 0; i < MIN(columns.count, (NSUInteger)SSVisibleColumns); i++) {
        NSDictionary *field = columns[i];
        CGFloat y = NSMinY(box)+HeaderHeight+RowHeight*i+1;
        NSString *fieldID = SSString(field, @"id");
        BOOL isKey = [primary containsObject:fieldID];
        BOOL isFK = [foreign containsObject:fieldID];
        BOOL inherited = SSString(field, @"inheritedFrom").length > 0;
        if (i % 2 == 1) {
            [[NSColor.labelColor colorWithAlphaComponent:.027] setFill];
            NSRectFillUsingOperation(NSMakeRect(NSMinX(box), y, box.size.width, RowHeight), NSCompositingOperationSourceOver);
        }
        if (isKey || isFK) {
            NSColor *color = isKey ? accent : NSColor.secondaryLabelColor;
            DrawIcon(isKey ? @"key.fill" : @"link", NSMakeRect(NSMinX(box)+10, y+3, 20, 20), color, 10);
        } else if (inherited) {
            DrawIcon(@"arrow.turn.down.right", NSMakeRect(NSMinX(box)+10, y+3, 20, 20), accent, 10);
        } else {
            Fill([NSBezierPath bezierPathWithOvalInRect:NSMakeRect(NSMinX(box)+18, y+12, 3, 3)],
                 NSColor.tertiaryLabelColor);
        }
        NSString *fieldName = SSString(field, @"name");
        NSString *fieldCode = SSString(field, @"code");
        BOOL showName = fieldName.length && ![fieldName isEqualToString:fieldCode];
        NSFontWeight weight = isKey ? NSFontWeightSemibold : NSFontWeightRegular;
        NSFont *labelFont = showName ? [NSFont systemFontOfSize:11.4 weight:weight]
            : [NSFont monospacedSystemFontOfSize:11.4 weight:weight];
        DrawText(showName ? fieldName : fieldCode, NSMakeRect(NSMinX(box)+35, y+6, 113, 19), labelFont,
                 inherited ? accent : NSColor.labelColor, NSTextAlignmentLeft);
        DrawText(SSString(field, @"type"), NSMakeRect(NSMinX(box)+147, y+6, 94, 19),
                 [NSFont monospacedSystemFontOfSize:10.3 weight:NSFontWeightRegular],
                 NSColor.secondaryLabelColor, NSTextAlignmentRight);
    }
    if (columns.count > (NSUInteger)SSVisibleColumns) {
        NSString *count = [NSString stringWithFormat:@"还有 %lu 个字段", columns.count-(NSUInteger)SSVisibleColumns];
        DrawText(count, NSMakeRect(NSMinX(box)+14, NSMaxY(box)-18, box.size.width-28, 15),
                 [NSFont systemFontOfSize:10 weight:NSFontWeightMedium], NSColor.secondaryLabelColor, NSTextAlignmentLeft);
    }
    [NSGraphicsContext restoreGraphicsState];
    [selected ? accent : SSRuleColor() setStroke];
    outline.lineWidth = selected ? 1.8 : 1;
    if (!container) [outline stroke];
}

- (void)drawReference:(NSDictionary *)ref {
    NSValue *a = self.boxes[SSString(ref, @"parent")], *b = self.boxes[SSString(ref, @"child")];
    if (!a || !b) return;
    NSRect from = a.rectValue, to = b.rectValue;
    NSString *kind = SSString(ref, @"class");
    BOOL rootLink = [kind isEqual:@"Inheritance"];
    BOOL childLink = [kind isEqual:@"InheritanceLink"];
    CGFloat dx = NSMidX(to)-NSMidX(from), dy = NSMidY(to)-NSMidY(from);
    NSPoint start, end, beforeEnd;
    NSBezierPath *route = [NSBezierPath bezierPath];
    NSArray *points = self.dragged ? @[] : SSArray(ref, @"diagramPath");
    if (points.count >= 2) {
        NSDictionary *first = points.firstObject, *last = points.lastObject;
        NSDictionary *previous = points[points.count-2];
        start = NSMakePoint([first[@"x"] doubleValue], [first[@"y"] doubleValue]);
        end = NSMakePoint([last[@"x"] doubleValue], [last[@"y"] doubleValue]);
        beforeEnd = NSMakePoint([previous[@"x"] doubleValue], [previous[@"y"] doubleValue]);
        [route moveToPoint:start];
        for (NSUInteger i = 1; i+1 < points.count; i++) {
            NSDictionary *point = points[i];
            [route lineToPoint:NSMakePoint([point[@"x"] doubleValue], [point[@"y"] doubleValue])];
        }
    } else if (a == b || [SSString(ref, @"child") isEqualToString:SSString(ref, @"parent")]) {
        start = NSMakePoint(NSMaxX(from), NSMinY(from)+26);
        end = NSMakePoint(NSMaxX(from), NSMinY(from)+76);
        beforeEnd = NSMakePoint(NSMaxX(from)+31, end.y);
        [route moveToPoint:start];
        [route lineToPoint:NSMakePoint(beforeEnd.x, start.y)];
        [route lineToPoint:beforeEnd];
    } else if (NSMaxX(from) < NSMinX(to) || NSMaxX(to) < NSMinX(from)) {
        start = NSMakePoint(dx > 0 ? NSMaxX(from) : NSMinX(from), NSMinY(from)+MIN(31, NSHeight(from)/2));
        end = NSMakePoint(dx > 0 ? NSMinX(to) : NSMaxX(to), NSMinY(to)+MIN(31, NSHeight(to)/2));
        CGFloat middle = (start.x+end.x)/2;
        beforeEnd = NSMakePoint(middle, end.y);
        [route moveToPoint:start];
        [route lineToPoint:NSMakePoint(middle,start.y)];
        [route lineToPoint:beforeEnd];
    }
    if (route.isEmpty) {
        start = NSMakePoint(NSMidX(from), dy >= 0 ? NSMaxY(from) : NSMinY(from));
        end = NSMakePoint(NSMidX(to), dy >= 0 ? NSMinY(to) : NSMaxY(to));
        CGFloat middle = (start.y+end.y)/2;
        beforeEnd = NSMakePoint(end.x,middle);
        [route moveToPoint:start];
        [route lineToPoint:NSMakePoint(start.x,middle)];
        [route lineToPoint:beforeEnd];
    }
    [route lineToPoint:end];
    self.links[SSString(ref, @"id")] = route;
    BOOL selected = [SSString(ref, @"id") isEqualToString:self.selectedReference];
    NSColor *color = [SSIndigo() colorWithAlphaComponent:selected ? .90 : .70];
    [color setStroke];
    route.lineWidth = selected ? 2.8 : 1.55;
    route.lineJoinStyle = NSLineJoinStyleRound;
    CGFloat dash[] = {0, 0, 0, 0};
    NSUInteger dashCount = 0;
    if ([kind isEqual:@"Impact"]) { dash[0] = 1.5; dash[1] = 3.2; dashCount = 2; }
    else if ([kind isEqual:@"Fulfillment"]) { dash[0] = 6; dash[1] = 3; dashCount = 2; }
    else if ([kind isEqual:@"RoleAssociation"]) { dash[0] = 7; dash[1] = 2; dash[2] = 1.5; dash[3] = 2; dashCount = 4; }
    if (dashCount) [route setLineDash:dash count:dashCount phase:0];
    [route stroke];
    if (childLink || (rootLink && [ref[@"notation"] isEqual:@"idef1x"])) return;
    if (!rootLink) {
        NSBezierPath *source = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(start.x-3.2,start.y-3.2,6.4,6.4)];
        Fill(source, SSCanvasColor());
        [source stroke];
    }
    CGFloat x = end.x-beforeEnd.x, y = end.y-beforeEnd.y;
    CGFloat length = hypot(x,y);
    if (length < 1) return;
    x /= length;
    y /= length;
    NSPoint stem = NSMakePoint(end.x-x*9, end.y-y*9);
    NSBezierPath *fork = [NSBezierPath bezierPath];
    NSPoint outer = rootLink ? stem : end;
    [fork moveToPoint:NSMakePoint(outer.x-y*5, outer.y+x*5)];
    [fork lineToPoint:rootLink ? end : stem];
    [fork lineToPoint:NSMakePoint(outer.x+y*5, outer.y-x*5)];
    fork.lineWidth = route.lineWidth;
    if (dashCount) [fork setLineDash:dash count:dashCount phase:0];
    [fork stroke];
}

- (NSPoint)modelPoint:(NSEvent *)event {
    NSPoint p = [self convertPoint:event.locationInWindow fromView:nil];
    return NSMakePoint((p.x-self.origin.x)/self.zoom, (p.y-self.origin.y)/self.zoom);
}

- (NSDictionary *)tableAtPoint:(NSPoint)point {
    for (NSDictionary *table in [SSArray(self.model, @"tables") reverseObjectEnumerator]) {
        if (NSPointInRect(point, self.boxes[table[@"id"]].rectValue)) return table;
    }
    return nil;
}

- (void)finishRelationshipAt:(NSString *)identifier {
    NSString *sourceID = self.relationshipStartID;
    self.relationshipStartID = @"";
    self.relationshipDragPending = NO;
    self.relationshipPreview = nil;
    self.needsDisplay = YES;
    if (!identifier.length || [sourceID isEqualToString:identifier]) return;
    [self.delegate diagram:self selectTable:identifier];
    [self.delegate diagram:self createRelationship:self.relationshipTool from:sourceID to:identifier];
}

- (void)mouseDown:(NSEvent *)event {
    [self.window makeFirstResponder:self];
    NSPoint p = [self modelPoint:event];
    NSDictionary *table = [self tableAtPoint:p];
    if (table) {
        NSString *identifier = SSString(table, @"id");
        NSRect box = self.boxes[identifier].rectValue;
        if (self.relationshipTool.length) {
            if (!self.relationshipStartID.length) {
                self.relationshipStartID = identifier;
                self.relationshipDragPending = [self.relationshipTool isEqualToString:@"Inheritance"];
                self.relationshipDragStart = p;
                [self.delegate diagram:self selectTable:identifier];
            } else {
                [self finishRelationshipAt:identifier];
            }
            self.needsDisplay = YES;
            return;
        }
        [self.delegate diagram:self selectTable:identifier];
        if (self.model[@"timeline"]) {
            if (event.clickCount > 1) [self.delegate diagram:self editTable:identifier];
            return;
        }
        if (event.clickCount > 1) {
            [self.delegate diagram:self editTable:identifier];
            return;
        }
        self.dragID = SSString(table[@"barkerSymbol"], @"parentID").length ? nil : identifier;
        self.dragStart = p;
        self.dragPosition = box.origin;
        self.dragged = NO;
        return;
    }
    if (self.relationshipTool.length) {
        self.relationshipTool = @"";
        [self.delegate diagram:self selectTable:@""];
        [self.delegate diagramDidCancelRelationshipTool:self];
        return;
    }
    for (NSString *identifier in self.links) {
        NSBezierPath *line = self.links[identifier];
        CGPathRef path = CGPathCreateCopyByStrokingPath(line.CGPath, NULL, 12, kCGLineCapRound, kCGLineJoinRound, 0);
        BOOL hit = CGPathContainsPoint(path, NULL, p, NO);
        CGPathRelease(path);
        if (!hit) continue;
        [self.delegate diagram:self selectReference:identifier];
        if (event.clickCount > 1) [self.delegate diagram:self editReference:identifier];
        return;
    }
    [self.delegate diagram:self selectTable:@""];
}

- (void)keyDown:(NSEvent *)event {
    if ([event.charactersIgnoringModifiers isEqualToString:@"\e"] && self.relationshipTool.length) {
        self.relationshipTool = @"";
        [self.delegate diagramDidCancelRelationshipTool:self];
        return;
    }
    [super keyDown:event];
}

- (void)resetCursorRects {
    [super resetCursorRects];
    if (self.relationshipTool.length) [self addCursorRect:self.bounds cursor:NSCursor.crosshairCursor];
}

- (void)mouseDragged:(NSEvent *)event {
    if (self.relationshipDragPending) {
        NSPoint point = [self modelPoint:event];
        if (!self.relationshipPreview &&
            hypot(point.x-self.relationshipDragStart.x, point.y-self.relationshipDragStart.y) < 3/self.zoom) return;
        [self autoscroll:event];
        self.relationshipPreview = [NSValue valueWithPoint:[self modelPoint:event]];
        self.needsDisplay = YES;
        return;
    }
    if (!self.dragID.length) return;
    NSPoint point = [self modelPoint:event];
    CGFloat dx = point.x-self.dragStart.x, dy = point.y-self.dragStart.y;
    if (!self.dragged && hypot(dx,dy) < 3/self.zoom) return;
    NSDictionary *table = SSRow(SSArray(self.model, @"tables"), self.dragID);
    NSDictionary *position = table[@"position"];
    self.dragPosition = NSMakePoint([position[@"x"] doubleValue]+dx, [position[@"y"] doubleValue]+dy);
    self.dragged = YES;
    [self updateBoxes];
    [self autoscroll:event];
}

- (void)mouseUp:(NSEvent *)event {
    if (self.relationshipDragPending) {
        self.relationshipDragPending = NO;
        if (self.relationshipPreview) {
            NSString *target = SSString([self tableAtPoint:[self modelPoint:event]], @"id");
            [self finishRelationshipAt:target];
        }
        return;
    }
    NSString *identifier = self.dragID;
    BOOL dragged = self.dragged;
    self.dragID = nil;
    self.dragged = NO;
    if (dragged) [self.delegate diagram:self moveTable:identifier to:self.dragPosition];
}

- (void)magnifyWithEvent:(NSEvent *)event {
    [self.delegate diagram:self magnifyBy:1 + event.magnification];
}
@end
