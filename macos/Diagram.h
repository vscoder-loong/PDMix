#import "Shared.h"

@class SSDiagram;

@protocol SSDiagramDelegate <NSObject>
- (void)diagram:(SSDiagram *)diagram selectTable:(NSString *)identifier;
- (void)diagram:(SSDiagram *)diagram selectReference:(NSString *)identifier;
- (void)diagram:(SSDiagram *)diagram moveTable:(NSString *)identifier to:(NSPoint)point;
- (void)diagram:(SSDiagram *)diagram editTable:(NSString *)identifier;
- (void)diagram:(SSDiagram *)diagram editReference:(NSString *)identifier;
- (void)diagram:(SSDiagram *)diagram createRelationship:(NSString *)kind from:(NSString *)sourceID to:(NSString *)targetID;
- (void)diagramDidCancelRelationshipTool:(SSDiagram *)diagram;
- (void)diagram:(SSDiagram *)diagram magnifyBy:(CGFloat)amount;
@end

@interface SSDiagram : NSView
@property (nonatomic, weak) id<SSDiagramDelegate> delegate;
@property (nonatomic, copy) NSDictionary *model;
@property (nonatomic, copy) NSString *selectedTable;
@property (nonatomic, copy) NSString *selectedReference;
@property (nonatomic, copy) NSString *relationshipTool;
@property (nonatomic) CGFloat zoom;
- (void)updateGeometry;
- (void)fit;
- (void)revealTable:(NSString *)identifier;
- (NSData *)dataForExportFormat:(NSString *)format error:(NSError **)error;
- (NSData *)imageForReport:(NSError **)error;
- (void)printDiagram:(NSWindow *)parent;
@end
