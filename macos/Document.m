#import "Shared.h"
#import "Workspace.h"

@implementation SSDocument

- (instancetype)init {
    self = [super init];
    if (self) _model = SSRun(@{@"command":@"new"}, nil)[@"model"];
    return self;
}

+ (BOOL)autosavesInPlace { return YES; }
+ (BOOL)canConcurrentlyReadDocumentsOfType:(NSString *)typeName { return YES; }

- (NSString *)displayName {
    if (self.fileURL) return super.displayName;
    NSString *name = SSString(self.model, @"name");
    return name.length ? name : super.displayName;
}

- (void)setModel:(NSDictionary *)model {
    _model = [model copy];
    [[NSNotificationCenter defaultCenter] postNotificationName:SSModelChanged object:self];
    for (NSWindowController *wc in self.windowControllers) [wc synchronizeWindowTitleWithDocumentName];
}

- (void)makeWindowControllers {
    NSRect screen = NSScreen.mainScreen.visibleFrame;
    CGFloat width = screen.size.width > 0 ? MIN(1510, screen.size.width-44) : 1390;
    CGFloat height = screen.size.height > 0 ? MIN(920, screen.size.height-46) : 800;
    NSWindow *window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0,0,width,height)
        styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable |
                  NSWindowStyleMaskResizable | NSWindowStyleMaskFullSizeContentView
        backing:NSBackingStoreBuffered defer:NO];
    window.minSize = NSMakeSize(875, 510);
    window.tabbingIdentifier = @"com.pdmix.workspace";
    window.contentViewController = [[SSWorkspace alloc] initWithDocument:self];
    [window center];
    NSWindowController *controller = [[NSWindowController alloc] initWithWindow:window];
    [self addWindowController:controller];
}

- (NSData *)dataOfType:(NSString *)typeName error:(NSError **)outError {
    NSMutableDictionary *file = [self.model mutableCopy];
    if ([SSString(self.repositoryBase, @"modelID") isEqual:SSString(self.model, @"documentID")]) {
        file[@"repositoryBase"] = self.repositoryBase;
    }
    return [NSJSONSerialization dataWithJSONObject:file
        options:NSJSONWritingPrettyPrinted | NSJSONWritingSortedKeys | NSJSONWritingWithoutEscapingSlashes error:outError];
}

- (BOOL)readFromData:(NSData *)data ofType:(NSString *)typeName error:(NSError **)outError {
    if (data.length > 64*1024*1024) {
        if (outError) *outError = SSError(@"模型文件超过 64 MB");
        return NO;
    }
    NSString *text = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
    if (!text) {
        if (outError) *outError = SSError(@"模型文件不是 UTF-8 文本");
        return NO;
    }
    NSDictionary *result = SSRun(@{@"command":@"decode",@"value":text},outError);
    if (!result) return NO;
    self.model = result[@"model"];
    NSDictionary *file = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    NSDictionary *base = [file[@"repositoryBase"] isKindOfClass:NSDictionary.class] ? file[@"repositoryBase"] : nil;
    self.repositoryBase = nil;
    if ([SSString(base, @"modelID") isEqual:SSString(self.model, @"documentID")] &&
        SSString(base, @"branch").length && SSString(base, @"revision").length) {
        self.repositoryBase = @{@"path":SSString(base, @"path"), @"endpoint":SSString(base, @"endpoint"),
            @"branch":SSString(base, @"branch"), @"revision":SSString(base, @"revision"), @"modelID":SSString(base, @"modelID")};
    }
    return YES;
}

- (BOOL)applyEdit:(NSDictionary *)edit name:(NSString *)name error:(NSError **)error {
    NSDictionary *previous = self.model;
    NSDictionary *result = SSRun(@{@"command":@"edit",@"model":previous,@"edit":edit}, error);
    if (!result) return NO;
    NSDictionary *next = result[@"model"];
    if ([next isEqual:previous]) return YES;
    [self replaceModel:next actionName:name];
    return YES;
}

- (void)replaceModel:(NSDictionary *)model actionName:(NSString *)name {
    [[[self undoManager] prepareWithInvocationTarget:self] replaceModel:self.model actionName:name];
    [[self undoManager] setActionName:name];
    self.model = model;
}
@end
