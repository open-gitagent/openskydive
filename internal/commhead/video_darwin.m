// The screen as H.264 video on macOS: the system's screen capture feeds
// the system's own encoder, and each encoded frame is handed to Go.

#import <CoreMedia/CoreMedia.h>
#import <Foundation/Foundation.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <VideoToolbox/VideoToolbox.h>

#include "video_darwin.h"

// goVideoFrame is Go's: one encoded frame, its NAL units each after a
// start code, whether it stands alone, and its time in microseconds.
extern void goVideoFrame(uintptr_t handle, void *data, int length, int64_t micros);

// OSDCapture is one capture of the screen and its encoder.
@interface OSDCapture : NSObject <SCStreamOutput, SCStreamDelegate>
@property uintptr_t handle;
@property(strong) SCStream *stream;
@property(strong) dispatch_queue_t queue;
@property(assign) VTCompressionSessionRef session;
// last is the newest picture of the screen, kept so it can be encoded
// again: the system sends no new picture while the screen stays the same.
@property(assign) CVPixelBufferRef last;
@end

// encoded takes one frame from the encoder and gives it to Go, turned
// from the encoder's form (each NAL unit after its length) into the form
// the video track sends (each after a start code), with the parameter
// sets before a frame that stands alone.
static void encoded(void *refcon, void *frameRefcon, OSStatus status, VTEncodeInfoFlags flags, CMSampleBufferRef sample) {
	if (status != noErr || sample == NULL || !CMSampleBufferDataIsReady(sample)) {
		return;
	}
	OSDCapture *capture = (__bridge OSDCapture *)refcon;
	static const uint8_t start[4] = {0, 0, 0, 1};
	NSMutableData *out = [NSMutableData data];

	BOOL alone = YES;
	CFArrayRef attachments = CMSampleBufferGetSampleAttachmentsArray(sample, false);
	if (attachments != NULL && CFArrayGetCount(attachments) > 0) {
		alone = !CFDictionaryContainsKey(CFArrayGetValueAtIndex(attachments, 0), kCMSampleAttachmentKey_NotSync);
	}
	int lengthSize = 4;
	CMFormatDescriptionRef format = CMSampleBufferGetFormatDescription(sample);
	size_t sets = 0;
	CMVideoFormatDescriptionGetH264ParameterSetAtIndex(format, 0, NULL, NULL, &sets, &lengthSize);
	for (size_t i = 0; alone && i < sets; i++) {
		const uint8_t *set;
		size_t n;
		if (CMVideoFormatDescriptionGetH264ParameterSetAtIndex(format, i, &set, &n, NULL, NULL) == noErr) {
			[out appendBytes:start length:4];
			[out appendBytes:set length:n];
		}
	}

	CMBlockBufferRef block = CMSampleBufferGetDataBuffer(sample);
	size_t total = CMBlockBufferGetDataLength(block);
	NSMutableData *units = [NSMutableData dataWithLength:total];
	if (CMBlockBufferCopyDataBytes(block, 0, total, units.mutableBytes) != kCMBlockBufferNoErr) {
		return;
	}
	const uint8_t *p = units.bytes;
	for (size_t at = 0; at + lengthSize <= total;) {
		size_t n = 0;
		for (int i = 0; i < lengthSize; i++) {
			n = n << 8 | p[at + i];
		}
		at += lengthSize;
		if (at + n > total) {
			break;
		}
		[out appendBytes:start length:4];
		[out appendBytes:p + at length:n];
		at += n;
	}
	CMTime time = CMSampleBufferGetPresentationTimeStamp(sample);
	goVideoFrame(capture.handle, (void *)out.bytes, (int)out.length, (int64_t)(CMTimeGetSeconds(time) * 1e6));
}

@implementation OSDCapture

// encode gives the encoder one picture, as a frame that stands alone
// when alone is set. It runs on the capture's queue.
- (void)encode:(CVPixelBufferRef)picture at:(CMTime)time alone:(BOOL)alone {
	NSDictionary *how = alone ? @{(__bridge NSString *)kVTEncodeFrameOptionKey_ForceKeyFrame : @YES} : nil;
	VTCompressionSessionEncodeFrame(self.session, picture, time, kCMTimeInvalid, (__bridge CFDictionaryRef)how, NULL, NULL);
}

// stream:didOutputSampleBuffer:ofType: takes each new picture of the
// screen from the system, keeps it and encodes it. A sample with no
// picture says only that the screen did not change.
- (void)stream:(SCStream *)stream didOutputSampleBuffer:(CMSampleBufferRef)sample ofType:(SCStreamOutputType)type {
	if (type != SCStreamOutputTypeScreen || !CMSampleBufferIsValid(sample)) {
		return;
	}
	CVPixelBufferRef picture = CMSampleBufferGetImageBuffer(sample);
	if (picture == NULL) {
		return;
	}
	CVPixelBufferRetain(picture);
	if (self.last != NULL) {
		CVPixelBufferRelease(self.last);
	}
	self.last = picture;
	[self encode:picture at:CMSampleBufferGetPresentationTimeStamp(sample) alone:NO];
}

// stream:didStopWithError: is called when the system ends the capture;
// frames stop coming, and the connection that shows them is closed by
// whoever watches it.
- (void)stream:(SCStream *)stream didStopWithError:(NSError *)error {
}

@end

// fail puts why in *why and returns NULL.
static void *fail(char **why, NSString *text) {
	*why = strdup(text.UTF8String);
	return NULL;
}

void *osdVideoStart(uintptr_t handle, int maxWidth, char **why) {
	dispatch_semaphore_t done = dispatch_semaphore_create(0);
	__block SCShareableContent *content = nil;
	__block NSError *problem = nil;
	[SCShareableContent getShareableContentWithCompletionHandler:^(SCShareableContent *c, NSError *e) {
		content = c;
		problem = e;
		dispatch_semaphore_signal(done);
	}];
	if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC)) != 0) {
		return fail(why, @"the system did not say what can be captured");
	}
	if (content == nil || content.displays.count == 0) {
		return fail(why, [NSString stringWithFormat:@"the screen cannot be captured: %@",
		                                            problem.localizedDescription ?: @"there is no display"]);
	}
	SCDisplay *display = content.displays.firstObject;
	for (SCDisplay *d in content.displays) {
		if (d.displayID == CGMainDisplayID()) {
			display = d;
		}
	}
	// The encoder takes even sizes only.
	int width = (int)display.width, height = (int)display.height;
	if (width > maxWidth) {
		height = height * maxWidth / width;
		width = maxWidth;
	}
	width &= ~1;
	height &= ~1;

	OSDCapture *capture = [OSDCapture new];
	capture.handle = handle;
	capture.queue = dispatch_queue_create("run.openskydive.screen", DISPATCH_QUEUE_SERIAL);

	VTCompressionSessionRef session = NULL;
	if (VTCompressionSessionCreate(NULL, width, height, kCMVideoCodecType_H264, NULL, NULL, NULL, encoded,
	                               (__bridge void *)capture, &session) != noErr) {
		return fail(why, @"the system gave no H.264 encoder");
	}
	// A frame is sent as soon as it is made, so none may wait for a later
	// one; a browser needs a frame that stands alone to start from.
	VTSessionSetProperty(session, kVTCompressionPropertyKey_RealTime, kCFBooleanTrue);
	VTSessionSetProperty(session, kVTCompressionPropertyKey_AllowFrameReordering, kCFBooleanFalse);
	VTSessionSetProperty(session, kVTCompressionPropertyKey_ProfileLevel, kVTProfileLevel_H264_Baseline_AutoLevel);
	VTSessionSetProperty(session, kVTCompressionPropertyKey_AverageBitRate, (__bridge CFNumberRef) @(2500000));
	// The encoder makes no frame that stands alone by itself: the caller
	// asks for each with osdVideoKeyframe, so a moving screen does not
	// get two at once.
	VTSessionSetProperty(session, kVTCompressionPropertyKey_MaxKeyFrameInterval, (__bridge CFNumberRef) @(INT32_MAX));
	VTCompressionSessionPrepareToEncodeFrames(session);
	capture.session = session;

	SCStreamConfiguration *how = [SCStreamConfiguration new];
	how.width = width;
	how.height = height;
	how.minimumFrameInterval = CMTimeMake(1, 15);
	how.pixelFormat = kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange;
	how.showsCursor = YES;
	SCContentFilter *all = [[SCContentFilter alloc] initWithDisplay:display excludingWindows:@[]];
	capture.stream = [[SCStream alloc] initWithFilter:all configuration:how delegate:capture];
	NSError *added = nil;
	if (![capture.stream addStreamOutput:capture type:SCStreamOutputTypeScreen sampleHandlerQueue:capture.queue error:&added]) {
		VTCompressionSessionInvalidate(session);
		CFRelease(session);
		return fail(why, [NSString stringWithFormat:@"the screen's capture could not be read: %@", added.localizedDescription]);
	}
	__block NSError *started = nil;
	[capture.stream startCaptureWithCompletionHandler:^(NSError *e) {
		started = e;
		dispatch_semaphore_signal(done);
	}];
	if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC)) != 0 || started != nil) {
		VTCompressionSessionInvalidate(session);
		CFRelease(session);
		return fail(why, [NSString stringWithFormat:@"the screen's capture did not start: %@",
		                                            started.localizedDescription ?: @"the system did not answer"]);
	}
	return (__bridge_retained void *)capture;
}

void osdVideoKeyframe(void *p) {
	OSDCapture *capture = (__bridge OSDCapture *)p;
	dispatch_async(capture.queue, ^{
		if (capture.last != NULL) {
			[capture encode:capture.last at:CMClockGetTime(CMClockGetHostTimeClock()) alone:YES];
		}
	});
}

void osdVideoStop(void *p) {
	OSDCapture *capture = (__bridge_transfer OSDCapture *)p;
	dispatch_semaphore_t done = dispatch_semaphore_create(0);
	[capture.stream stopCaptureWithCompletionHandler:^(NSError *e) {
		dispatch_semaphore_signal(done);
	}];
	dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC));
	// The queue is emptied before the encoder goes, so no picture reaches
	// an encoder that is gone; the encoder then finishes what it holds
	// before the capture its frames go to is freed.
	dispatch_sync(capture.queue, ^{
	});
	VTCompressionSessionCompleteFrames(capture.session, kCMTimeInvalid);
	VTCompressionSessionInvalidate(capture.session);
	CFRelease(capture.session);
	if (capture.last != NULL) {
		CVPixelBufferRelease(capture.last);
	}
}
