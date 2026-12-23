#import <AppKit/AppKit.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>

NS_ASSUME_NONNULL_BEGIN

extern NSString * const SSModelType;
extern NSString * const SSModelChanged;
extern NSString * const SSCardPasteboardType;
extern const CGFloat SSCardWidth;
extern const NSInteger SSVisibleColumns;

NSString *SSString(NSDictionary *row, NSString *key);
NSArray *SSArray(NSDictionary *row, NSString *key);
NSDictionary * _Nullable SSRow(NSArray<NSDictionary *> *rows, NSString *identifier);
NSString *SSLabel(NSDictionary *table);
NSString *SSGraphName(NSDictionary *object);
NSDictionary<NSString *, NSString *> *SSModelTypes(void);
NSString *SSDialectName(NSString *dialect);
NSArray<NSArray<NSString *> *> *SSDialects(void);
NSColor *SSIndigo(void);
NSColor *SSCanvasColor(void);
NSColor *SSCardColor(void);
NSColor *SSRuleColor(void);
NSImage * _Nullable SSSymbol(NSString *name, NSString *label);
NSTextField *SSLabelField(NSString *text, CGFloat size, NSFontWeight weight, NSColor *color);
NSStackView *SSStack(NSArray<NSView *> *views, NSUserInterfaceLayoutOrientation orientation, CGFloat spacing);
NSScrollView *SSScroll(NSView *documentView, BOOL horizontal);
NSButton *SSButton(NSString *label, NSString * _Nullable symbol, id _Nullable target, SEL _Nullable action);
NSDictionary * _Nullable SSRun(NSDictionary *request, NSError **error);
void SSShowError(NSWindow * _Nullable window, NSError *error);
void SSChooseJavaSource(NSWindow * _Nullable window, void (^completion)(NSURL *directory, NSString *jdk));
NSError *SSError(NSString *message);

@interface SSDocument : NSDocument
@property (copy, nullable) NSURL *importURL;
@property (nonatomic, copy) NSDictionary *model;
@property (nonatomic, copy, nullable) NSDictionary *repositoryBase;
- (void)replaceModel:(NSDictionary *)model actionName:(NSString *)name;
- (BOOL)applyEdit:(NSDictionary *)edit name:(NSString *)name error:(NSError **)error;
@end

@protocol SSModelPresenter
- (SSDocument *)presentModel:(NSDictionary *)model;
- (void)chooseXSDURLInWindow:(nullable NSWindow *)parent updating:(BOOL)updating completion:(void (^)(NSURL *))completion;
@end

NS_ASSUME_NONNULL_END
